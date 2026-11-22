package app

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func (a *App) settingsView(c *ui.Context, cfg config.Config) {
	a.ensureSettings(cfg)
	e := &a.settingsEditor
	runtime := a.runtimeSnapshot()

	ui.Scroll(c).Fill().Padding(20).Children(func() {
		ui.Column(c).Gap(14).Children(func() {
			pageTitle(c, "Settings")

			card(c, func() {
				ui.Form(c, func() {
					ui.Field(c, "restic binary", func() {
						ui.Row(c).Gap(6).Children(func() {
							ui.TextInput(c, &e.ResticPath).Grow(1).Placeholder("restic (leave default to use PATH)")
							ui.Button(c, "Test restic").OnClick(a.testResticPath)
						})
					}).Description("Shown as detected by `restic version`.")
					ui.Field(c, "Detected version", func() {
						version := e.ResticVersion
						if version == "" {
							version = runtime.ResticVersion
						}
						if version == "" {
							version = "not checked yet"
						}
						muted(c, version)
					})
					ui.Field(c, "REST server URL", func() {
						ui.TextInput(c, &e.RESTURL).Placeholder("https://restic.example.com/")
					}).Description("Used to prefill new sources. Sources remain the source of truth.")
					ui.Field(c, "REST username", func() {
						ui.TextInput(c, &e.RestUsername).Placeholder("Default rest-server user (optional)")
					})
					ui.Field(c, "CA certificate", func() {
						ui.Row(c).Gap(6).Children(func() {
							ui.TextInput(c, &e.CACertPath).Grow(1).Placeholder("PEM file for --cacert (optional)")
							ui.Button(c, "Browse…").OnClick(func() {
								a.pickFile("Choose a CA certificate", e.CACertPath, func(p string) { e.CACertPath = p })
							})
						})
					})
					ui.Field(c, "Download folder", func() {
						ui.Row(c).Gap(6).Children(func() {
							ui.TextInput(c, &e.DownloadFolder).Grow(1).Placeholder("Default folder for pulled copies")
							ui.Button(c, "Browse…").OnClick(func() {
								a.pickFolder("Default download folder for pulled copies", e.DownloadFolder, func(p string) { e.DownloadFolder = p })
							})
						})
					})
				})
			})

			card(c, func() {
				ui.Column(c).Gap(8).Children(func() {
					ui.Checkbox(c, &e.StartHidden, "Only launch in the system tray (don't open a window on start)")
					ui.Checkbox(c, &e.Notifications, "Show notifications")
					ui.Checkbox(c, &e.StartWithOS, "Start Backup Manager when I log in")
					ui.Checkbox(c, &e.Ducky, "Activate Ducky")
					ui.Row(c).Gap(8).Children(func() {
						ui.Spacer(c)
						ui.Link(c, "Ducky art by CazBee ↗", "https://caz-bee.itch.io/ducky-3").FontSize(11)
					})
					if a.secrets != nil {
						if ok, known, err := a.secrets.Available(); known && !ok {
							errorText(c, "The OS credential store is unavailable. Repository passwords are kept in config.json; protect that file.")
							if err != nil {
								muted(c, err.Error())
							}
						}
					}
					for _, warning := range a.store.Warnings() {
						errorText(c, warning)
					}
				})
			})

			ui.Row(c).Gap(10).Children(func() {
				ui.PrimaryButton(c, "Save settings").OnClick(a.saveSettings)
				ui.Button(c, "Open app-data folder").OnClick(func() {
					mygo.Shell.OpenPath(a.paths.Dir)
				})
			})
			if e.Status != "" {
				muted(c, e.Status)
			}
		})
	})
}

func (a *App) ensureSettings(cfg config.Config) {
	e := &a.settingsEditor
	if e.Loaded {
		return
	}
	s := cfg.Settings
	e.ResticPath = s.ResticPath
	if e.ResticPath == "" {
		e.ResticPath = "restic"
	}
	e.RESTURL = s.RESTURL
	e.RestUsername = s.RestUsername
	e.CACertPath = s.CACertPath
	if s.DownloadFolder != nil {
		e.DownloadFolder = *s.DownloadFolder
	}
	e.StartHidden = s.StartHidden
	e.Notifications = s.NotificationsEnabled
	e.StartWithOS = s.StartWithOS
	e.Ducky = s.ActivateDucky
	e.Loaded = true
	a.loadResticVersion()
}

func (a *App) loadResticVersion() {
	e := &a.settingsEditor
	path := e.ResticPath
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		svc := restic.New(path, a.paths.ResticCache)
		version, err := svc.Version(ctx)
		a.uiUpdate(func() {
			if err != nil {
				e.ResticVersion = "Not found: " + err.Error()
			} else {
				e.ResticVersion = version
			}
		})
	}()
}

func (a *App) testResticPath() {
	a.loadResticVersion()
	a.settingsEditor.Status = "Checking restic…"
}

func (a *App) saveSettings() {
	e := &a.settingsEditor
	path := e.ResticPath
	if path == "" {
		path = "restic"
	}
	e.ResticPath = path
	a.restic.SetBinary(path)

	err := a.store.Update(func(c *config.Config) error {
		s := &c.Settings
		s.ResticPath = path
		s.StartHidden = e.StartHidden
		s.NotificationsEnabled = e.Notifications
		s.StartWithOS = e.StartWithOS
		s.ActivateDucky = e.Ducky
		s.RESTURL = e.RESTURL
		s.RestUsername = e.RestUsername
		s.CACertPath = e.CACertPath
		if e.DownloadFolder == "" {
			s.DownloadFolder = nil
		} else {
			folder := e.DownloadFolder
			s.DownloadFolder = &folder
		}
		return nil
	})
	if err != nil {
		e.Status = "Save failed: " + err.Error()
		return
	}
	a.notifier.SetEnabled(e.Notifications)
	a.startHidden = e.StartHidden
	if err := mygo.App.SetOpenAtLogin(e.StartWithOS); err != nil {
		e.Status = "Saved, but start at login could not be changed: " + err.Error()
	} else {
		e.Status = "Settings saved."
	}
	a.loadResticVersion()
	a.redraw()
}
