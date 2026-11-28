// Package app holds Backup Manager's state, lifecycle and native UI.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/notify"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
	"github.com/bethaniae/backup-daemon/internal/secrets"
	"github.com/bethaniae/backup-daemon/resources"
)

// services are the long-lived dependencies shared by the shell and pages.
// They contain no per-screen state.
type services struct {
	store    *config.Store
	restic   *restic.Service
	sched    *scheduler.Scheduler
	notifier notifier
	secrets  secretStore
	log      *slog.Logger
	paths    config.Paths
	resolver repositoryResolver
	host     *uiHost
	status   *appRuntime
}

func (s *services) config() config.Config { return s.store.Snapshot() }

// App is the application shell. It wires the services, owns the window and
// tray, routes navigation and coordinates scheduler events. Per-screen state
// lives with the page that mutates it.
type App struct {
	*services

	tray *mygo.Tray
	// trayPause is the Pause/Resume menu item.
	trayPause *mygo.MenuItem

	quitting bool

	nav      string
	sources  *sourcesPage
	backups  *backupsPage
	settings *settingsPage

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
		services: &services{
			store: store, restic: svc, secrets: secretStore, log: log,
			paths: store.Paths(), host: &uiHost{}, status: &appRuntime{},
		},
		nav: "dashboard",
	}
	a.resolver = repositoryResolver{store: store, secrets: secretStore}
	a.notifier = notify.New(a.showWindow, log)
	a.notifier.SetEnabled(cfg.Settings.NotificationsEnabled)
	a.sched = scheduler.New(scheduler.Options{
		Store: store, Runner: svc, Notifier: a.notifier,
		Resolver: a.resolver.Resolve,
		Events: scheduler.Events{
			Started:  a.onBackupStarted,
			Progress: a.onBackupProgress,
			Finished: a.onBackupFinished,
			Idle:     a.onBackupIdle,
		},
		Logger: log,
	})
	a.sources = newSourcesPage(a.services)
	a.backups = newBackupsPage(a.services)
	a.settings = newSettingsPage(a.services)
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
	return a.config().Settings.StartHidden || mygo.App.WasOpenedAtLogin()
}

func (a *App) redraw() {
	a.host.Redraw()
}

// uiUpdate marshals a UI mutation to the main thread. When no window exists
// (headless view tests) it runs inline.
func (a *App) uiUpdate(fn func()) {
	a.host.Update(fn)
}

// --- scheduler events ----------------------------------------------------

func (a *App) onBackupStarted(job config.Job) {
	a.status.Started(job)
	if a.tray != nil {
		a.tray.SetToolTip("Backing up: " + job.Name)
	}
	a.uiUpdate(func() { a.sources.backupStarted(job) })
	a.redraw()
}

func (a *App) onBackupProgress(job config.Job, p restic.Progress) {
	if a.status.Progress(job, p) {
		a.redraw()
	}
}

func (a *App) onBackupFinished(entry scheduler.RunEntry) {
	a.status.Finished(entry)
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.uiUpdate(func() {
		a.sources.backupFinished(entry)
		// The snapshots on the Backups page are now stale.
		a.backups.invalidate()
	})
	a.redraw()
}

func (a *App) onBackupIdle(job config.Job) {
	a.status.Idle()
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.redraw()
}

// --- restic plumbing -----------------------------------------------------

func (a *App) checkRestic() {
	version, err := a.restic.Version(context.Background())
	a.status.ResticChecked(version, err)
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
	win := a.host.Window()
	if win == nil {
		return
	}
	win.Show()
	if win.IsMinimized() {
		win.Restore()
	}
	win.Focus()
}

// navigate switches pages without showing the window.
func (a *App) navigate(view string) {
	a.nav = view
	a.navigated()
}

func (a *App) openView(view string) {
	a.navigate(view)
	a.showWindow()
	a.redraw()
}

func (a *App) navigated() {
	switch a.nav {
	case "backups":
		a.backups.ensure(a.config())
	case "sources":
		a.sources.ensure(a.config())
	case "settings":
		a.settings.ensure(a.config())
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
