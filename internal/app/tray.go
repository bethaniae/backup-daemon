package app

import (
	"github.com/egoist/mygo"

	"github.com/bethaniae/backup-daemon/resources"
)

func (a *App) createTray() {
	pauseLabel := "Pause schedule"
	if a.sched.Paused() {
		pauseLabel = "Resume schedule"
	}
	a.trayPause = &mygo.MenuItem{
		ID:    "pause",
		Label: pauseLabel,
		Click: func(*mygo.MenuItem, *mygo.Window) { a.togglePause() },
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Open Dashboard", Click: func(*mygo.MenuItem, *mygo.Window) { a.openView("dashboard") }},
		{Label: "Sync new data now", Click: func(*mygo.MenuItem, *mygo.Window) { a.syncNow() }},
		mygo.Separator(),
		a.trayPause,
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	})

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "backup-manager",
		Icon:    resources.Tray,
		ToolTip: "Backup Manager",
		Menu:    menu,
	})
	if err != nil {
		// Some Wayland compositors have no tray. The window becomes the
		// primary surface, which is the same fallback the C# app used.
		a.log.Warn("tray unavailable; continuing with the main window", "error", err)
		a.tray = nil
		return
	}
	a.tray = tray
}
