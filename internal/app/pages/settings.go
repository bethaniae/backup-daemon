package pages

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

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

// SettingsPage owns the Settings screen editor. All fields are
// main-thread-only.
type SettingsPage struct {
	svc    *lib.Services
	editor settingsEditor
}

func NewSettingsPage(svc *lib.Services) *SettingsPage {
	return &SettingsPage{svc: svc}
}

func (p *SettingsPage) View(c *ui.Context, cfg config.Config) {
	p.Ensure(cfg)
	e := &p.editor
	state := p.svc.Status.Snapshot()

	ui.Column(c).Fill().Padding(20, 20).Gap(14).Children(func() {
		components.PageTitle(c, "Settings")

		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(14).Children(func() {
				components.Card(c, func() {
					ui.Form(c, func() {
						ui.Field(c, "restic binary", func() {
							ui.Row(c).Gap(6).Children(func() {
								ui.TextInput(c, &e.ResticPath).Grow(1).Placeholder("restic (leave default to use PATH)")
								ui.Button(c, "Test restic").OnClick(p.testResticPath)
							})
						}).Description("Shown as detected by `restic version`.")
						ui.Field(c, "Detected version", func() {
							version := e.ResticVersion
							if version == "" {
								version = state.ResticVersion
							}
							if version == "" {
								version = "not checked yet"
							}
							components.Muted(c, version)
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
									p.svc.Host.PickFile("Choose a CA certificate", e.CACertPath, func(path string) { e.CACertPath = path })
								})
							})
						})
						ui.Field(c, "Download folder", func() {
							ui.Row(c).Gap(6).Children(func() {
								ui.TextInput(c, &e.DownloadFolder).Grow(1).Placeholder("Default folder for pulled copies")
								ui.Button(c, "Browse…").OnClick(func() {
									p.svc.Host.PickFolder("Default download folder for pulled copies", e.DownloadFolder, func(path string) { e.DownloadFolder = path })
								})
							})
						})
					})
				})

				components.Card(c, func() {
					ui.Column(c).Gap(8).Children(func() {
						ui.Checkbox(c, &e.StartHidden, "Only launch in the system tray (don't open a window on start)")
						ui.Checkbox(c, &e.Notifications, "Show notifications")
						ui.Checkbox(c, &e.StartWithOS, "Start Backup Manager when I log in")
						ui.Checkbox(c, &e.Ducky, "Activate Ducky")
						ui.Row(c).Gap(8).Children(func() {
							ui.Spacer(c)
							ui.Link(c, "Ducky art by CazBee ↗", "https://caz-bee.itch.io/ducky-3").FontSize(11)
						})
						if p.svc.Secrets != nil {
							if ok, known, err := p.svc.Secrets.Available(); known && !ok {
								components.ErrorText(c, "The OS credential store is unavailable. Repository passwords are kept in config.json; protect that file.")
								if err != nil {
									components.Muted(c, err.Error())
								}
							}
						}
						for _, warning := range p.svc.Store.Warnings() {
							components.ErrorText(c, warning)
						}
					})
				})
			})
		})

		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).Gap(10).Children(func() {
				ui.PrimaryButton(c, "Save settings").OnClick(p.saveSettings)
				ui.Button(c, "Open app-data folder").OnClick(func() {
					mygo.Shell.OpenPath(p.svc.Paths.Dir)
				})
			})
			if e.Status != "" {
				components.Muted(c, e.Status)
			}
		})
	})
}

func (p *SettingsPage) Ensure(cfg config.Config) {
	e := &p.editor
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
	p.loadResticVersion()
}

func (p *SettingsPage) loadResticVersion() {
	e := &p.editor
	path := e.ResticPath
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		svc := restic.New(path, p.svc.Paths.ResticCache)
		version, err := svc.Version(ctx)
		p.svc.Host.Update(func() {
			if err != nil {
				e.ResticVersion = "Not found: " + err.Error()
			} else {
				e.ResticVersion = version
			}
		})
	}()
}

func (p *SettingsPage) testResticPath() {
	p.loadResticVersion()
	p.editor.Status = "Checking restic…"
}

func (p *SettingsPage) saveSettings() {
	e := &p.editor
	path := e.ResticPath
	if path == "" {
		path = "restic"
	}
	e.ResticPath = path
	p.svc.Restic.SetBinary(path)

	err := p.svc.Store.Update(func(c *config.Config) error {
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
	p.svc.Notifier.SetEnabled(e.Notifications)
	if err := mygo.App.SetOpenAtLogin(e.StartWithOS); err != nil {
		e.Status = "Saved, but start at login could not be changed: " + err.Error()
	} else {
		e.Status = "Settings saved."
	}
	p.loadResticVersion()
	p.svc.Host.Redraw()
}
