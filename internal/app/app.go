// Package app holds Backup Manager's state, lifecycle and native UI.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/notify"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
	"github.com/bethaniae/backup-daemon/internal/secrets"
	"github.com/bethaniae/backup-daemon/resources"
)

// App is the application state. Runtime state read by the views is guarded
// by mu; view/editor state is only touched on MyGo's main thread.
type App struct {
	store    *config.Store
	restic   *restic.Service
	sched    *scheduler.Scheduler
	notifier notifier
	secrets  secretStore
	log      *slog.Logger
	paths    config.Paths

	win  *mygo.Window
	tray *mygo.Tray
	// trayPause is the Pause/Resume menu item.
	trayPause *mygo.MenuItem

	quitting    bool
	startHidden bool

	mu             sync.Mutex
	backing        bool
	backingJob     string
	progress       restic.Progress
	progressSet    bool
	recent         []scheduler.RunEntry
	resticMissing  bool
	resticVersion  string
	status         string
	keyringWarning string

	// Main-thread navigation and editor state.
	view                                      string
	repoList, jobList, snapList, contentsList ui.ListState
	repoSel, jobSel, snapSel, contentSel      int

	repoEditor     repoEditor
	jobEditor      jobEditor
	settingsEditor settingsEditor

	// Backup page state.
	backupRepoID    string
	snapshots       []restic.Snapshot
	snapRepoLoaded  string
	snapLoading     bool
	contents        []string
	contentsFor     string
	contentsLoading bool
	snapStatus      string
	snapBusy        bool

	// Confirmation dialogs.
	confirmRepoDelete bool
	confirmJobDelete  bool

	mascot *mascot
}

// notifier is the notification surface the app and scheduler need.
type notifier interface {
	Show(title, body string, isError bool)
	SetEnabled(enabled bool)
}

// secretStore is the credential store surface the app needs.
type secretStore interface {
	config.SecretStore
	Available() (ok bool, known bool, err error)
}

// schedulerRunEntry keeps dashboard code short.
type schedulerRunEntry = scheduler.RunEntry

type repoEditor struct {
	ID           string
	Name         string
	LocalPath    string
	Location     string
	Password     string
	RestUsername string
	RestPassword string
	CACertPath   string
	Notes        string
	Status       string
	Busy         bool
	Loaded       bool
}

type jobEditor struct {
	ID       string
	Name     string
	RepoID   string
	Excludes string
	Tags     string
	Schedule time.Time
	Enabled  bool
	Status   string
	Busy     bool
	Loaded   bool
}

type settingsEditor struct {
	Loaded         bool
	ResticPath     string
	ResticVersion  string
	RESTURL        string
	RestUsername   string
	CACertPath     string
	DownloadFolder string
	StartHidden    bool
	Notifications  bool
	StartWithOS    bool
	Ducky          bool
	Status         string
}

// New loads config and wires the services.
func New(log *slog.Logger) (*App, error) {
	if log == nil {
		log = slog.Default()
	}
	dataDir, err := config.DataDir()
	if err != nil {
		return nil, err
	}
	secretStore := secrets.New()
	store, err := config.Open(dataDir, secretStore, log)
	if err != nil {
		return nil, err
	}
	cfg := store.Snapshot()
	svc := restic.New(cfg.Settings.ResticPath, store.Paths().ResticCache)

	a := &App{
		store: store, secrets: secretStore, log: log, paths: store.Paths(),
		restic: svc, view: "dashboard",
		repoSel: -1, jobSel: -1, snapSel: -1, contentSel: -1,
	}
	a.notifier = notify.New(a.showWindow, log)
	a.notifier.SetEnabled(cfg.Settings.NotificationsEnabled)
	a.sched = scheduler.New(scheduler.Options{
		Store: store, Runner: svc, Notifier: a.notifier,
		Resolver: a.resolveRepository,
		Events: scheduler.Events{
			Started:  a.onBackupStarted,
			Progress: a.onBackupProgress,
			Finished: a.onBackupFinished,
			Idle:     a.onBackupIdle,
		},
		Logger: log,
	})
	a.startHidden = cfg.Settings.StartHidden
	if sheet, err := ui.DecodeBitmap(resources.DuckySheet); err == nil {
		a.mascot = newMascot(sheet)
	} else {
		log.Warn("decode ducky spritesheet", "error", err)
	}
	return a, nil
}

// Start begins background work. Call after the window and tray exist.
func (a *App) Start() {
	a.sched.Start(context.Background())
	a.syncAutostart()
	go a.checkRestic()
}

// Stop shuts down the scheduler and its restic subprocesses.
func (a *App) Stop() {
	a.sched.Stop()
}

// Paths expose the app-data locations (used by main's logging).
func (a *App) Paths() config.Paths { return a.paths }

// StartHidden reports whether the window should start hidden.
func (a *App) StartHidden() bool {
	return a.startHidden || mygo.App.WasOpenedAtLogin()
}

func (a *App) config() config.Config { return a.store.Snapshot() }

func (a *App) redraw() {
	if a.win != nil {
		a.win.Update(func() {})
	}
}

// --- runtime state -------------------------------------------------------

type runtimeState struct {
	Backing        bool
	BackingJob     string
	Percent        float64
	Detail         string
	Indeterminate  bool
	Recent         []scheduler.RunEntry
	ResticMissing  bool
	ResticVersion  string
	Status         string
	KeyringWarning string
}

func (a *App) runtimeSnapshot() runtimeState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return runtimeState{
		Backing:        a.backing,
		BackingJob:     a.backingJob,
		Percent:        a.progress.PercentDone * 100,
		Detail:         progressDetail(a.progress),
		Indeterminate:  !a.progressSet || a.progress.TotalBytes <= 0 || a.progress.PercentDone <= 0,
		Recent:         append([]scheduler.RunEntry(nil), a.recent...),
		ResticMissing:  a.resticMissing,
		ResticVersion:  a.resticVersion,
		Status:         a.status,
		KeyringWarning: a.keyringWarning,
	}
}

func (a *App) onBackupStarted(job config.Job) {
	a.mu.Lock()
	a.backing = true
	a.backingJob = job.Name
	a.progress = restic.Progress{}
	a.progressSet = false
	a.mu.Unlock()
	if a.tray != nil {
		a.tray.SetToolTip("Backing up: " + job.Name)
	}
	a.uiUpdate(func() {
		if a.jobEditor.ID == job.ID {
			a.jobEditor.Busy = true
			a.jobEditor.Status = "Running…"
		}
	})
	a.redraw()
}

func (a *App) onBackupProgress(job config.Job, p restic.Progress) {
	if p.MessageType != "status" {
		return
	}
	a.mu.Lock()
	a.backing = true
	a.backingJob = job.Name
	a.progress = p
	a.progressSet = true
	a.mu.Unlock()
	a.redraw()
}

func (a *App) onBackupFinished(entry scheduler.RunEntry) {
	a.mu.Lock()
	a.recent = append(a.recent, entry)
	if len(a.recent) > 200 {
		a.recent = a.recent[len(a.recent)-200:]
	}
	a.backing = false
	a.backingJob = ""
	a.progress = restic.Progress{}
	a.progressSet = false
	if entry.Success {
		a.status = fmt.Sprintf("Last backup: %s (%s)", entry.JobName, entry.TimestampUTC.In(time.Local).Format("Jan 2, 15:04"))
	} else {
		a.status = "Last backup failed: " + entry.Detail
	}
	a.mu.Unlock()
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.uiUpdate(func() {
		if a.jobEditor.ID == entry.JobID {
			a.jobEditor.Busy = false
			if entry.Success {
				a.jobEditor.Status = "Done."
			} else {
				a.jobEditor.Status = "Failed: " + entry.Detail
			}
		}
		// The snapshots on the Backups page are now stale.
		a.snapRepoLoaded = ""
	})
	a.redraw()
}

func (a *App) onBackupIdle(job config.Job) {
	a.mu.Lock()
	a.backing = false
	a.backingJob = ""
	a.progress = restic.Progress{}
	a.progressSet = false
	a.mu.Unlock()
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.redraw()
}

func progressDetail(p restic.Progress) string {
	var parts []string
	if p.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("%s / %s files", humanCount(p.FilesDone), humanCount(p.TotalFiles)))
	}
	if p.CurrentFile != "" {
		parts = append(parts, filepath.Base(p.CurrentFile))
	}
	if len(parts) == 0 {
		return "Preparing backup…"
	}
	return strings.Join(parts, " — ")
}

func (a *App) setKeyringWarning(msg string) {
	a.mu.Lock()
	a.keyringWarning = msg
	a.mu.Unlock()
}

// --- restic plumbing -----------------------------------------------------

// resolveRepository fills in credentials for a configured repository.
func (a *App) resolveRepository(repo config.Repository) (restic.Repository, error) {
	cfg := a.config()
	password, err := config.ResolveRepositoryPassword(repo, a.secrets)
	if err != nil {
		return restic.Repository{}, err
	}
	user := repo.RestUsername
	if user == "" {
		user = cfg.Settings.RestUsername
	}
	ca := repo.CACertPath
	if ca == "" {
		ca = cfg.Settings.CACertPath
	}
	return restic.Repository{
		Location:     repo.Location,
		Password:     password,
		RESTUsername: user,
		RESTPassword: config.ResolveRESTPassword(repo, a.secrets),
		CACertPath:   ca,
		LocalPath:    repo.LocalPath,
	}, nil
}

func (a *App) checkRestic() {
	version, err := a.restic.Version(context.Background())
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.resticMissing = true
		a.resticVersion = ""
		a.status = "restic not found — set its path in Settings."
	} else {
		a.resticMissing = false
		a.resticVersion = version
		a.status = "Everything is up to date."
	}
	a.redraw()
}

func (a *App) syncNow() {
	cfg := a.config()
	for _, job := range cfg.Jobs {
		if !job.Enabled {
			continue
		}
		if !a.sched.RunNow(job.ID) {
			a.notifier.Show("Backup already running", fmt.Sprintf("'%s' is already running.", job.Name), true)
		}
		return
	}
	a.notifier.Show("Nothing to sync", "Add a backup job on the Sources tab first.", true)
}

func (a *App) syncAutostart() {
	want := a.config().Settings.StartWithOS
	if mygo.App.OpenAtLogin() == want {
		return
	}
	if err := mygo.App.SetOpenAtLogin(want); err != nil {
		a.log.Warn("set start at login", "enabled", want, "error", err)
	}
}

// --- tray / lifecycle helpers -------------------------------------------

func (a *App) showWindow() {
	if a.win == nil {
		return
	}
	a.win.Show()
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Focus()
}

func (a *App) openView(view string) {
	a.view = view
	a.showWindow()
	a.redraw()
}

func (a *App) navigated(view string) {
	switch view {
	case "backups":
		a.ensureBackups()
	case "sources":
		a.ensureSources()
	case "settings":
		a.ensureSettings(a.config())
	}
}

func (a *App) togglePause() {
	paused := a.sched.TogglePause()
	if a.trayPause != nil {
		if paused {
			a.trayPause.SetLabel("Resume schedule")
		} else {
			a.trayPause.SetLabel("Pause schedule")
		}
	}
	if paused {
		a.notifier.Show("Schedule paused", "Scheduled backups will not run until you resume.", false)
	}
	a.redraw()
}

// isValidRepositoryLocation reports whether restic can be pointed at loc.
func isValidRepositoryLocation(loc string) bool {
	// restic accepts absolute and relative local paths as well as every
	// scheme prefix. Only emptiness is clearly invalid.
	return strings.TrimSpace(loc) != ""
}

func normalizeLocation(loc string) string {
	loc = strings.TrimSpace(loc)
	lower := strings.ToLower(loc)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "rest:" + loc
	}
	return loc
}

func parseList(text string, sep string) []string {
	var out []string
	for _, part := range strings.Split(text, sep) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var errMissingPassword = errors.New("enter the repository password")
