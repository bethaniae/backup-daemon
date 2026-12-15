// Package app holds Backup Manager's state, lifecycle and native UI.
package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/pages"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/crashlog"
	"github.com/bethaniae/backup-daemon/internal/notify"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
	"github.com/bethaniae/backup-daemon/internal/secrets"
	"github.com/bethaniae/backup-daemon/resources"
)

// App is the application shell. It wires the services, owns the window and
// tray, routes navigation and coordinates scheduler events. Per-screen state
// lives with the page that mutates it.
type App struct {
	*lib.Services

	tray *mygo.Tray
	// trayPause is the Pause/Resume menu item.
	trayPause *mygo.MenuItem

	quitting bool
	ctx      context.Context
	cancel   context.CancelFunc

	stopMu            sync.Mutex
	stopStarted       bool
	stopDone          chan struct{}
	shutdownDone      bool
	shutdownInitiated bool

	// The shell's retained state. Views bind to these signals; handlers and
	// scheduler events change them, and only what reads them updates.
	nav       *ui.Signal[string]
	status    *ui.Signal[lib.RuntimeState]
	paused    *ui.Signal[bool]
	configRev *ui.Signal[int]

	dashboard *pages.DashboardPage
	sources   *pages.SourcesPage
	jobs      *pages.JobsPage
	backups   *pages.BackupsPage
	explorer  *pages.ExplorerPage
	settings  *pages.SettingsPage

	mascot *components.Mascot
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
	crashlog.ConfigurePath(store.Paths().CrashLog)
	cfg := store.Snapshot()
	svc := restic.New(cfg.Settings.ResticPath, store.Paths().ResticCache)
	svc.SetStrictSFTPHostKeys(cfg.Settings.StrictSFTPHostKeys)

	status := &lib.AppRuntime{}
	status.AttachHistory(store)
	a := &App{
		Services: &lib.Services{
			Store: store, Restic: svc, Secrets: secretStore, Log: log,
			Paths: store.Paths(), Host: &lib.UiHost{}, Status: status,
		},
	}
	a.initUI()
	a.Resolver = lib.NewRepositoryResolver(store, secretStore)
	a.Notifier = notify.New(a.showWindow, log)
	a.Notifier.SetEnabled(cfg.Settings.NotificationsEnabled)
	a.Sched = scheduler.New(scheduler.Options{
		Store: store, Runner: svc, Notifier: a.Notifier,
		Resolver: a.Resolver.Resolve,
		Events: scheduler.Events{
			Started:  a.onBackupStarted,
			Progress: a.onBackupProgress,
			Finished: a.onBackupFinished,
			Idle:     a.onBackupIdle,
		},
		Logger: log,
	})
	if cfg.Settings.SchedulePaused {
		a.Sched.SetPaused(true)
		a.paused.Set(true)
	}

	dashboardStore := pages.DashboardStore{
		Status:          a.status,
		Config:          a.Config,
		ConfigVersion:   a.configRev,
		WarningsVersion: a.configRev,
		SyncNow:         a.syncNow,
		Navigate:        a.navigate,
		Warnings:        store.Warnings,
	}
	a.dashboard = pages.NewDashboardPage(dashboardStore)
	a.sources = pages.NewSourcesPage(a.Services)
	a.jobs = pages.NewJobsPage(a.Services)
	a.backups = pages.NewBackupsPage(a.Services)
	a.explorer = pages.NewExplorerPage(a.Services, a.sources.SelectedID)
	a.settings = pages.NewSettingsPage(a.Services)
	if sheet, err := ui.DecodeBitmap(resources.DuckySheet); err == nil {
		a.mascot = components.NewMascot(sheet)
	} else {
		log.Warn("decode ducky spritesheet", "error", err)
	}
	a.SetConfigChanged(func() {
		a.configRev.Update(func(v int) int { return v + 1 })
		a.status.Set(a.Status.Snapshot())
	})
	a.SetResticProber(func() {
		a.Services.Go(a.checkRestic)
	})
	return a, nil
}

// initUI makes the shell's signals. It is separate so tests can build an
// App literal without a config or a window.
func (a *App) initUI() {
	a.nav = ui.NewSignal("dashboard")
	a.status = ui.NewSignalFunc(a.Status.Snapshot(), nil)
	a.paused = ui.NewSignal(false)
	a.configRev = ui.NewSignal(0)
	a.ctx, a.cancel = context.WithCancel(context.Background())
	if a.Services != nil {
		a.Services.Ctx = a.ctx
	}
}

func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// Start begins background work. Call after the window and tray exist.
func (a *App) Start() {
	a.Sched.Start(a.context())
	a.syncAutostart()
	a.Services.Go(a.checkRestic)
}

// Stop cancels page work and shuts down the scheduler and its restic
// subprocesses before the process exits. It is idempotent; concurrent callers
// wait for the same shutdown to finish.
func (a *App) Stop() {
	a.stopMu.Lock()
	if a.stopDone == nil {
		a.stopDone = make(chan struct{})
	}
	done := a.stopDone
	if a.stopStarted {
		a.stopMu.Unlock()
		<-done
		return
	}
	a.stopStarted = true
	a.stopMu.Unlock()

	if a.cancel != nil {
		a.cancel()
	}
	if a.Sched != nil {
		a.Sched.Stop()
	}
	if a.Services != nil {
		a.Services.StopWork(5 * time.Second)
	}

	a.stopMu.Lock()
	a.shutdownDone = true
	close(done)
	a.stopMu.Unlock()
}

// beginShutdown claims responsibility for starting an asynchronous shutdown.
func (a *App) beginShutdown() bool {
	a.stopMu.Lock()
	defer a.stopMu.Unlock()
	if a.shutdownInitiated {
		return false
	}
	a.shutdownInitiated = true
	return true
}

func (a *App) shutdownComplete() bool {
	a.stopMu.Lock()
	defer a.stopMu.Unlock()
	return a.shutdownDone
}

// Paths expose the app-data locations (used by main's logging).
func (a *App) Paths() config.Paths { return a.Store.Paths() }

// StartHidden reports whether the window should start hidden.
func (a *App) StartHidden() bool {
	return a.Config().Settings.StartHidden || mygo.App.WasOpenedAtLogin()
}

// uiUpdate marshals a UI mutation to the main thread. When no window exists
// (headless view tests) it runs inline.
func (a *App) uiUpdate(fn func()) {
	a.Host.Update(fn)
}

// publishStatus copies the runtime's snapshot into the status signal that
// views read. Scheduler events run off the main thread, so this goes through
// uiUpdate.
func (a *App) publishStatus() {
	a.uiUpdate(func() {
		a.status.Set(a.Status.Snapshot())
	})
}

// --- scheduler events ----------------------------------------------------

func (a *App) onBackupStarted(job config.Job) {
	a.Status.Started(job)
	a.uiUpdate(func() {
		a.setTrayToolTip(a.Status.Snapshot())
		a.jobs.BackupStarted(job)
		a.status.Set(a.Status.Snapshot())
	})
}

func (a *App) onBackupProgress(job config.Job, p restic.Progress) {
	if a.Status.Progress(job, p) {
		a.publishStatus()
	}
}

func (a *App) onBackupFinished(entry scheduler.RunEntry) {
	a.Status.Finished(entry)
	a.uiUpdate(func() {
		a.setTrayToolTip(a.Status.Snapshot())
		a.jobs.BackupFinished(entry)
		// The snapshot lists on the Backups and Explorer pages are now stale.
		a.backups.Invalidate()
		a.explorer.Invalidate()
		a.configRev.Update(func(v int) int { return v + 1 })
		a.status.Set(a.Status.Snapshot())
	})
}

func (a *App) onBackupIdle(job config.Job) {
	a.Status.Idle(job)
	a.uiUpdate(func() {
		a.setTrayToolTip(a.Status.Snapshot())
		a.status.Set(a.Status.Snapshot())
	})
}

func (a *App) setTrayToolTip(state lib.RuntimeState) {
	if a.tray != nil {
		a.tray.SetToolTip(trayToolTip(state))
	}
}

func trayToolTip(state lib.RuntimeState) string {
	if state.Backing {
		return "Backing up: " + state.BackingJob
	}
	return "Backup Manager"
}

// --- restic plumbing -----------------------------------------------------

// resticVersionTimeout bounds the startup/Settings re-probe so a hung restic
// binary cannot leave the status unchecked forever. Tests may shorten it.
var resticVersionTimeout = 5 * time.Second

func (a *App) checkRestic() {
	probe := a.Status.BeginResticProbe()
	ctx, cancel := context.WithTimeout(a.context(), resticVersionTimeout)
	defer cancel()
	version, err := a.Restic.Version(ctx)
	a.Status.ResticChecked(probe, version, err)
	a.publishStatus()
}

func (a *App) syncNow() {
	cfg := a.Config()
	enabled := 0
	for _, job := range cfg.Jobs {
		if !job.Enabled {
			continue
		}
		enabled++
		if a.Sched.IsRunning(job.ID) {
			continue
		}
		if a.Sched.RunNow(job.ID) {
			return
		}
	}
	if enabled > 0 {
		a.Notifier.Show("Backup already running", "All enabled backup jobs are already running.", true)
		return
	}
	a.Notifier.Show("Nothing to sync", "Add a backup job on the Jobs tab first.", true)
}

func (a *App) syncAutostart() {
	want := a.Config().Settings.StartWithOS
	if mygo.App.OpenAtLogin() == want {
		return
	}
	if err := mygo.App.SetOpenAtLogin(want); err != nil {
		a.Log.Warn("set start at login", "enabled", want, "error", err)
	}
}

// --- tray / lifecycle helpers -------------------------------------------

func (a *App) showWindow() {
	win := a.Host.Window()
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
	a.nav.Set(view)
}

func (a *App) openView(view string) {
	a.navigate(view)
	a.showWindow()
}

func (a *App) togglePause() {
	paused := a.Sched.TogglePause()
	if a.Store != nil {
		if err := a.Store.Update(func(c *config.Config) error {
			c.Settings.SchedulePaused = paused
			return nil
		}); err != nil && a.Log != nil {
			a.Log.Warn("persist schedule pause state", "paused", paused, "error", err)
		}
	}
	a.paused.Set(paused)
	if a.trayPause != nil {
		if paused {
			a.trayPause.SetLabel("Resume schedule")
		} else {
			a.trayPause.SetLabel("Pause schedule")
		}
	}
	if paused && a.Notifier != nil {
		a.Notifier.Show("Schedule paused", "Scheduled backups will not run until you resume.", false)
	}
}
