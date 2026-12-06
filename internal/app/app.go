// Package app holds Backup Manager's state, lifecycle and native UI.
package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/pages"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/notify"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
	"github.com/bethaniae/backup-daemon/internal/secrets"
	"github.com/bethaniae/backup-daemon/resources"
)

// services are the long-lived dependencies shared by the shell and pages.
// They contain no per-screen state.

// App is the application shell. It wires the services, owns the window and
// tray, routes navigation and coordinates scheduler events. Per-screen state
// lives with the page that mutates it.
type App struct {
	*lib.Services

	tray *mygo.Tray
	// trayPause is the Pause/Resume menu item.
	trayPause *mygo.MenuItem

	quitting bool

	nav       string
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
	cfg := store.Snapshot()
	svc := restic.New(cfg.Settings.ResticPath, store.Paths().ResticCache)

	a := &App{
		Services: &lib.Services{
			Store: store, Restic: svc, Secrets: secretStore, Log: log,
			Paths: store.Paths(), Host: &lib.UiHost{}, Status: &lib.AppRuntime{},
		},
		nav: "dashboard",
	}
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

	dashboardStore := pages.DashboardStore{
		State:    a.Status.Snapshot,
		SyncNow:  a.syncNow,
		Navigate: a.navigate,
		Warnings: store.Warnings,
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
	return a, nil
}

// Start begins background work. Call after the window and tray exist.
func (a *App) Start() {
	a.Sched.Start(context.Background())
	a.syncAutostart()
	go a.checkRestic()
}

// Stop shuts down the scheduler and its restic subprocesses.
func (a *App) Stop() {
	a.Sched.Stop()
}

// Paths expose the app-data locations (used by main's logging).
func (a *App) Paths() config.Paths { return a.Store.Paths() }

// StartHidden reports whether the window should start hidden.
func (a *App) StartHidden() bool {
	return a.Config().Settings.StartHidden || mygo.App.WasOpenedAtLogin()
}

func (a *App) redraw() {
	a.Host.Redraw()
}

// uiUpdate marshals a UI mutation to the main thread. When no window exists
// (headless view tests) it runs inline.
func (a *App) uiUpdate(fn func()) {
	a.Host.Update(fn)
}

// --- scheduler events ----------------------------------------------------

func (a *App) onBackupStarted(job config.Job) {
	a.Status.Started(job)
	if a.tray != nil {
		a.tray.SetToolTip("Backing up: " + job.Name)
	}
	a.uiUpdate(func() { a.jobs.BackupStarted(job) })
	a.redraw()
}

func (a *App) onBackupProgress(job config.Job, p restic.Progress) {
	if a.Status.Progress(job, p) {
		a.redraw()
	}
}

func (a *App) onBackupFinished(entry scheduler.RunEntry) {
	a.Status.Finished(entry)
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.uiUpdate(func() {
		a.jobs.BackupFinished(entry)
		// The snapshots on the Backups page are now stale.
		a.backups.Invalidate()
	})
	a.redraw()
}

func (a *App) onBackupIdle(job config.Job) {
	a.Status.Idle()
	if a.tray != nil {
		a.tray.SetToolTip("Backup Manager")
	}
	a.redraw()
}

// --- restic plumbing -----------------------------------------------------

func (a *App) checkRestic() {
	version, err := a.Restic.Version(context.Background())
	a.Status.ResticChecked(version, err)
	a.redraw()
}

func (a *App) syncNow() {
	cfg := a.Config()
	for _, job := range cfg.Jobs {
		if !job.Enabled {
			continue
		}
		if !a.Sched.RunNow(job.ID) {
			a.Notifier.Show("Backup already running", fmt.Sprintf("'%s' is already running.", job.Name), true)
		}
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
		a.backups.Ensure(a.Config())
	case "sources":
		a.sources.Ensure(a.Config())
	case "jobs":
		a.jobs.Ensure(a.Config())
	case "explorer":
		a.explorer.Ensure(a.Config())
	case "settings":
		a.settings.Ensure(a.Config())
	}
}

func (a *App) togglePause() {
	paused := a.Sched.TogglePause()
	if a.trayPause != nil {
		if paused {
			a.trayPause.SetLabel("Resume schedule")
		} else {
			a.trayPause.SetLabel("Pause schedule")
		}
	}
	if paused {
		a.Notifier.Show("Schedule paused", "Scheduled backups will not run until you resume.", false)
	}
	a.redraw()
}
