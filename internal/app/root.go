package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/version"
)

func (a *App) rootView() {
	a.Host.CaptureContext(ui.Current())
	ui.Row().Style(styles.Root).Children(func() {
		ui.Column().Style(styles.Sidebar).Children(func() {
			ui.Text("Backup Manager").Style(styles.AppTitle)
			ui.Textf("version %s", version.Current()).Style(styles.AppMeta)
			ui.Sidebar(a.nav, func() {
				ui.SidebarItem("dashboard", nil, "Dashboard")
				ui.SidebarItem("sources", nil, "Sources")
				ui.SidebarItem("jobs", nil, "Jobs")
				ui.SidebarItem("backups", nil, "Backups")
				ui.SidebarItem("explorer", nil, "Explorer")
				ui.SidebarItem("settings", nil, "Settings")
			}).Style(styles.SidebarNav)
			ui.Spacer()
			ui.Show(func() bool { return a.paused.Get() }, func() {
				ui.Text("Schedule paused").Style(styles.AppMeta)
				ui.Button("Resume schedule").OnClick(func() {
					if a.Sched != nil {
						a.togglePause()
					}
				})
			}, func() {
				ui.Text("Schedule active").Style(styles.AppMeta)
				ui.Button("Pause schedule").OnClick(func() {
					if a.Sched != nil {
						a.togglePause()
					}
				})
			})
			ui.Show(func() bool { return a.status.Get().Backing }, func() {
				ui.Text("Backing up…").Style(styles.AppBusy)
			})
		})

		ui.Column().Style(styles.Content).Children(func() {
			// The page changes when the user navigates, or when config.json
			// changes under it (a save, a finished backup): each mount reads
			// the fresh snapshot, while the pages keep their own state in
			// signals across mounts.
			ui.Dynamic(func() {
				nav := a.nav.Get()
				a.configRev.Get()
				cfg := a.Config()
				switch nav {
				case "sources":
					a.sources.View(cfg)
				case "jobs":
					a.jobs.View(cfg)
				case "backups":
					a.backups.View(cfg)
				case "explorer":
					a.explorer.View(cfg)
				case "settings":
					a.settings.View(cfg)
				default:
					a.dashboard.View()
				}
			})
			ui.Show(func() bool {
				a.configRev.Get()
				return a.Config().Settings.ActivateDucky && a.mascot != nil
			}, func() {
				if a.mascot != nil {
					a.mascot.MascotView()
				}
			})
		})
	})
}
