package pages

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/components"
	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/pathutil"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

type settingsEditor struct {
	Loaded bool

	ResticPath     *ui.Signal[string]
	ResticVersion  *ui.Signal[string]
	RESTURL        *ui.Signal[string]
	RestUsername   *ui.Signal[string]
	CACertPath     *ui.Signal[string]
	DownloadFolder *ui.Signal[string]
	StartHidden    *ui.Signal[bool]
	Notifications  *ui.Signal[bool]
	StartWithOS    *ui.Signal[bool]
	StrictSFTP     *ui.Signal[bool]
	Ducky          *ui.Signal[bool]
	Status         *ui.Signal[string]
}

func newSettingsEditor() settingsEditor {
	return settingsEditor{
		ResticPath:     newSignal(""),
		ResticVersion:  newSignal(""),
		RESTURL:        newSignal(""),
		RestUsername:   newSignal(""),
		CACertPath:     newSignal(""),
		DownloadFolder: newSignal(""),
		StartHidden:    newSignal(false),
		Notifications:  newSignal(false),
		StartWithOS:    newSignal(false),
		StrictSFTP:     newSignal(false),
		Ducky:          newSignal(false),
		Status:         newSignal(""),
	}
}

// SettingsPage owns the Settings screen editor. All fields are
// main-thread-only.
type SettingsPage struct {
	svc      *lib.Services
	editor   settingsEditor
	probeGen int
	// setOpenAtLogin is overridable in tests; production uses MyGo.
	setOpenAtLogin   func(bool) error
	confirmBackupDel *ui.Signal[bool]
}

func NewSettingsPage(svc *lib.Services) *SettingsPage {
	return &SettingsPage{
		svc: svc, editor: newSettingsEditor(),
		setOpenAtLogin:   mygo.App.SetOpenAtLogin,
		confirmBackupDel: newSignal(false),
	}
}

func (p *SettingsPage) View(cfg config.Config) {
	// Load the editor in a watch's apply, where writes belong, rather than
	// in the view body.
	ensureOnMount(func() { p.Ensure(cfg) })
	e := &p.editor
	state := p.svc.Status.Snapshot()

	ui.Column().Style(styles.PageSpaced).Children(func() {
		components.PageTitle("Settings")

		ui.ScrollView().Style(styles.Bounded).Children(func() {
			ui.Column().Style(styles.Stack).Children(func() {
				components.Card(func() {
					ui.Form(func() {
						ui.Field("restic binary", func() {
							ui.Row().Style(styles.FieldRow).Children(func() {
								ui.TextInput(e.ResticPath).Placeholder("restic (leave default to use PATH)").Style(styles.Grow)
								ui.Button("Test restic").OnClick(p.testResticPath)
							})
						}).Description("Shown as detected by `restic version`.")
						ui.Field("Detected version", func() {
							ui.Text(func() string {
								version := e.ResticVersion.Get()
								if version == "" {
									version = state.ResticVersion
								}
								if version == "" {
									version = "not checked yet"
								}
								return version
							}).Style(styles.Muted)
						})
						ui.Field("REST server URL", func() {
							ui.TextInput(e.RESTURL).Placeholder("https://restic.example.com/")
						}).Description("Used to prefill new sources. Sources remain the source of truth.")
						ui.Field("REST username", func() {
							ui.TextInput(e.RestUsername).Placeholder("Default rest-server user (optional)")
						})
						ui.Field("CA certificate", func() {
							ui.Row().Style(styles.FieldRow).Children(func() {
								ui.TextInput(e.CACertPath).Placeholder("PEM file for --cacert (optional)").Style(styles.Grow)
								ui.Button("Browse…").OnClick(func() {
									p.svc.Host.PickFile("Choose a CA certificate", e.CACertPath.Peek(), func(path string) {
										e.CACertPath.Set(path)
									})
								})
							})
						})
						ui.Field("Download folder", func() {
							ui.Row().Style(styles.FieldRow).Children(func() {
								ui.TextInput(e.DownloadFolder).Placeholder("Default folder for pulled copies").Style(styles.Grow)
								ui.Button("Browse…").OnClick(func() {
									p.svc.Host.PickFolder("Default download folder for pulled copies", e.DownloadFolder.Peek(), func(path string) {
										e.DownloadFolder.Set(path)
									})
								})
							})
						})
					})
				})

				components.Card(func() {
					ui.Column().Style(styles.StackTight).Children(func() {
						ui.Checkbox(e.StartHidden, "Only launch in the system tray (don't open a window on start)")
						ui.Checkbox(e.Notifications, "Show notifications")
						ui.Checkbox(e.StartWithOS, "Start Backup Manager when I log in")
						ui.Checkbox(e.StrictSFTP, "Verify SSH host keys for sftp: sources (use known_hosts; fail instead of prompting)")
						ui.Checkbox(e.Ducky, "Activate Ducky")
						ui.Row().Style(styles.ControlRow).Children(func() {
							ui.Spacer()
							ui.Link("Ducky art by CazBee ↗", "https://caz-bee.itch.io/ducky-3").Style(styles.SmallLink)
						})
						if p.svc.Secrets != nil {
							if ok, known, err := p.svc.Secrets.Available(); known && !ok {
								components.ErrorText("The OS credential store is unavailable. Repository passwords are kept in config.json; protect that file.")
								if err != nil {
									components.Muted(err.Error())
								}
							}
						}
						for _, warning := range p.svc.Store.Warnings() {
							components.ErrorText(warning)
						}
						if p.svc.Status != nil {
							if warning := p.svc.Status.Snapshot().KeyringWarning; warning != "" {
								components.ErrorText("Credential store warning: " + warning)
							}
						}
						if p.svc.Store.HasLegacyBackup() {
							ui.Row().Style(styles.ControlRow).Children(func() {
								components.Muted("config.pre-go.json may still contain plaintext passwords from the previous app.")
								ui.Button("Delete old config backup").OnClick(func() {
									if p.confirmBackupDel != nil {
										p.confirmBackupDel.Set(true)
									}
								})
							})
						}
					})
				})
			})
		})

		ui.Column().Style(styles.StackTight).Children(func() {
			ui.Row().Style(styles.Toolbar).Children(func() {
				ui.PrimaryButton("Save settings").OnClick(p.saveSettings)
				ui.Button("Open app-data folder").OnClick(func() {
					mygo.Shell.OpenPath(p.svc.Paths.Dir)
				})
			})
			ui.Show(func() bool { return e.Status.Get() != "" }, func() {
				ui.Text(e.Status).Style(styles.Status)
			})
		})
	})
	if p.confirmBackupDel != nil {
		ui.AlertDialog(p.confirmBackupDel, "Delete the old config backup?",
			"This permanently removes config.pre-go.json, which may contain plaintext passwords from the previous app.",
			ui.AlertButton{Label: "Cancel"},
			ui.AlertButton{Label: "Delete", Destructive: true, OnClick: p.DeleteLegacyBackup})
	}
}

func (p *SettingsPage) Ensure(cfg config.Config) {
	e := &p.editor
	if e.Loaded {
		return
	}
	settings := cfg.Settings
	path, err := pathutil.Binary(settings.ResticPath)
	if err != nil || path == "" {
		path = "restic"
	}
	caPath, err := pathutil.Absolute(settings.CACertPath)
	if err != nil {
		caPath = settings.CACertPath
	}
	restURL := restic.RESTLocationFromURL(settings.RESTURL)
	e.ResticPath.Set(path)
	e.RESTURL.Set(restURL)
	e.RestUsername.Set(strings.TrimSpace(settings.RestUsername))
	e.CACertPath.Set(caPath)
	if settings.DownloadFolder != nil {
		if folder, err := pathutil.Absolute(*settings.DownloadFolder); err == nil {
			e.DownloadFolder.Set(folder)
		} else {
			e.DownloadFolder.Set(*settings.DownloadFolder)
		}
	} else {
		e.DownloadFolder.Set("")
	}
	e.StartHidden.Set(settings.StartHidden)
	e.Notifications.Set(settings.NotificationsEnabled)
	e.StartWithOS.Set(settings.StartWithOS)
	e.StrictSFTP.Set(settings.StrictSFTPHostKeys)
	e.Ducky.Set(settings.ActivateDucky)
	e.ResticVersion.Set("")
	e.Loaded = true
	p.loadResticVersion(false)
}

// loadResticVersion probes the configured restic binary. Only the latest
// probe may update the editor; reportStatus also sets the test status line.
func (p *SettingsPage) loadResticVersion(reportStatus bool) {
	e := &p.editor
	path, pathErr := pathutil.Binary(e.ResticPath.Get())
	p.probeGen++
	gen := p.probeGen
	if pathErr != nil {
		e.ResticVersion.Set("Not found: " + pathErr.Error())
		if reportStatus {
			e.Status.Set("restic test failed: " + pathErr.Error())
		}
		return
	}
	p.svc.Go(func() {
		ctx, cancel := context.WithTimeout(p.svc.Context(), 20*time.Second)
		defer cancel()
		svc := restic.New(path, p.svc.Paths.ResticCache)
		version, err := svc.Version(ctx)
		p.svc.Host.Update(func() {
			if gen != p.probeGen {
				return
			}
			if err != nil {
				e.ResticVersion.Set("Not found: " + err.Error())
				if reportStatus {
					e.Status.Set("restic test failed: " + err.Error())
				}
				return
			}
			e.ResticVersion.Set(version)
			if reportStatus {
				e.Status.Set("restic found: " + version)
			}
		})
	})
}

func (p *SettingsPage) testResticPath() {
	p.editor.Status.Set("Checking restic…")
	p.loadResticVersion(true)
}

func (p *SettingsPage) saveSettings() {
	e := &p.editor
	path, err := pathutil.Binary(e.ResticPath.Get())
	if err != nil {
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	caPath, err := pathutil.RequireFile(e.CACertPath.Get(), "CA certificate")
	if err != nil {
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	restURL := restic.RESTLocationFromURL(e.RESTURL.Get())
	restUser := strings.TrimSpace(e.RestUsername.Get())
	folder, err := pathutil.Absolute(e.DownloadFolder.Get())
	if err != nil {
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	e.ResticPath.Set(path)
	e.RESTURL.Set(restURL)
	e.RestUsername.Set(restUser)
	e.CACertPath.Set(caPath)
	e.DownloadFolder.Set(folder)
	p.svc.Restic.SetBinary(path)

	err = p.svc.Store.Update(func(c *config.Config) error {
		settings := &c.Settings
		settings.ResticPath = path
		settings.StartHidden = e.StartHidden.Get()
		settings.NotificationsEnabled = e.Notifications.Get()
		settings.StartWithOS = e.StartWithOS.Get()
		settings.StrictSFTPHostKeys = e.StrictSFTP.Get()
		settings.ActivateDucky = e.Ducky.Get()
		settings.RESTURL = restURL
		settings.RestUsername = restUser
		settings.CACertPath = caPath
		if folder == "" {
			settings.DownloadFolder = nil
		} else {
			settings.DownloadFolder = &folder
		}
		return nil
	})
	if err != nil {
		e.Status.Set("Save failed: " + err.Error())
		return
	}
	p.svc.Notifier.SetEnabled(e.Notifications.Get())
	p.svc.Restic.SetStrictSFTPHostKeys(e.StrictSFTP.Get())
	setOpenAtLogin := p.setOpenAtLogin
	if setOpenAtLogin == nil {
		setOpenAtLogin = mygo.App.SetOpenAtLogin
	}
	if err := setOpenAtLogin(e.StartWithOS.Get()); err != nil {
		e.Status.Set("Saved, but start at login could not be changed: " + err.Error())
	} else {
		e.Status.Set("Settings saved.")
	}
	p.svc.ConfigChanged()
	p.svc.ProbeRestic()
	p.loadResticVersion(false)
}

// DeleteLegacyBackup removes config.pre-go.json after user confirmation.
func (p *SettingsPage) DeleteLegacyBackup() {
	if p.confirmBackupDel != nil {
		p.confirmBackupDel.Set(false)
	}
	if err := p.svc.Store.RemoveLegacyBackup(); err != nil {
		p.editor.Status.Set("Could not delete old config backup: " + err.Error())
		return
	}
	p.editor.Status.Set("Old config backup deleted.")
	p.svc.ConfigChanged()
}
