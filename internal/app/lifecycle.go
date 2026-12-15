package app

import (
	"log/slog"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/crashlog"
	"github.com/bethaniae/backup-daemon/internal/version"
)

// Run starts the single-instance MyGo application.
func Run(log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	mygo.App.SetName("Backup Manager")
	if v := mygo.App.Version(); v != "" {
		version.Value = v
		version.Full = v
	}
	mygo.App.SetVersion(version.Current())

	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	var a *App
	mygo.App.OnSecondInstance(func([]string, string) {
		if a != nil {
			a.showWindow()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		// The tray keeps the app alive.
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if a == nil {
			return
		}
		if e.SessionEnding {
			// The OS may end the process as soon as this returns, so the
			// work has to be synchronous (and bounded by Stop's timeouts).
			a.quitting = true
			a.Stop()
			return
		}
		if a.shutdownComplete() {
			return
		}
		// Do the wait and cancellation off the UI thread so tray callbacks
		// and painting cannot deadlock with shutdown. Quit again once clean.
		e.PreventDefault()
		if a.beginShutdown() {
			go func() {
				defer crashlog.Recover()
				a.Stop()
				mygo.App.Quit()
			}()
		}
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if a != nil && !hasVisibleWindows {
			a.showWindow()
		}
	})

	mygo.App.WhenReady(func() {
		var err error
		a, err = New(log)
		if err != nil {
			log.Error("startup failed", "error", err)
			mygo.Dialog.Error("Backup Manager could not start", err.Error())
			mygo.App.Quit()
			return
		}
		log.Info("backup manager starting", "version", version.Current(), "data_dir", a.Paths().Dir)
		a.createWindow()
		a.createTray()
		a.Start()

		if a.tray == nil || !a.StartHidden() {
			a.showWindow()
		}
	})

	return mygo.App.Run()
}

func (a *App) createWindow() {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "Backup Manager",
		Width:     900,
		Height:    600,
		MinWidth:  720,
		MinHeight: 480,
		Hidden:    a.StartHidden(),
		Content:   ui.View(a.rootView),
	})
	a.Host.SetWindow(win)
	win.OnClose(func(e *mygo.CloseEvent) {
		if a.quitting {
			return
		}
		if a.tray == nil {
			// No tray to return to: closing the window quits the app.
			a.quitting = true
			mygo.App.Quit()
			return
		}
		e.PreventDefault()
		win.Hide()
	})
	if a.mascot != nil {
		a.mascot.SetActive(!a.StartHidden())
	}
	win.OnFocus(func() {
		if a.mascot != nil {
			a.mascot.SetActive(true)
		}
		win.Invalidate()
	})
	win.OnBlur(func() {
		if a.mascot != nil {
			a.mascot.SetActive(false)
		}
	})

	// A notification shown before the first frame is fine; a hidden start
	// still builds the window so tray actions can show it instantly.
	if a.StartHidden() {
		win.Hide()
	}
}
