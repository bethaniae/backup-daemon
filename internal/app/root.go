package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/version"
)

func (a *App) rootView(c *ui.Context) {
	t := c.Theme()
	cfg := a.Config()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Width(220).Padding(14, 16).Gap(10).Background(t.Surface).Children(func() {
			ui.Text(c, "Backup Manager").FontSize(18).Bold()
			ui.Textf(c, "version %s", version.Current()).FontSize(11).TextColor(t.TextMuted)
			nav := ui.Sidebar(c, &a.nav, func() {
				ui.SidebarItem(c, "dashboard", nil, "Dashboard")
				ui.SidebarItem(c, "sources", nil, "Sources")
				ui.SidebarItem(c, "jobs", nil, "Jobs")
				ui.SidebarItem(c, "backups", nil, "Backups")
				ui.SidebarItem(c, "explorer", nil, "Explorer")
				ui.SidebarItem(c, "settings", nil, "Settings")
			}).Grow(1).Background(ui.Transparent)
			if nav.Changed() {
				a.navigated()
			}
			ui.Spacer(c)
			state := "Schedule active"
			if a.Sched.Paused() {
				state = "Schedule paused"
			}
			ui.Text(c, state).FontSize(11).TextColor(t.TextMuted)
			if a.Status.Snapshot().Backing {
				ui.Text(c, "Backing up…").FontSize(11).TextColor(t.Accent)
			}
		})

		ui.Column(c).Grow(1).Children(func() {
			switch a.nav {
			case "sources":
				a.sources.View(c, cfg)
			case "jobs":
				a.jobs.View(c, cfg)
			case "backups":
				a.backups.View(c, cfg)
			case "explorer":
				a.explorer.View(c, cfg)
			case "settings":
				a.settings.View(c, cfg)
			default:
				a.dashboard.View(c, cfg)
			}
			if cfg.Settings.ActivateDucky && a.mascot != nil {
				a.mascot.MascotView(c)
			}
		})
	})
}
