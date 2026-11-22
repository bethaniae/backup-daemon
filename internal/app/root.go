package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/version"
)

func (a *App) rootView(c *ui.Context) {
	t := c.Theme()
	cfg := a.config()
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Width(220).Padding(14, 16).Gap(10).Background(t.Surface).Children(func() {
			ui.Text(c, "Backup Manager").FontSize(18).Bold()
			ui.Textf(c, "version %s", version.Current()).FontSize(11).TextColor(t.TextMuted)
			nav := ui.Sidebar(c, &a.view, func() {
				ui.SidebarItem(c, "dashboard", nil, "Dashboard")
				ui.SidebarItem(c, "sources", nil, "Sources")
				ui.SidebarItem(c, "backups", nil, "Backups")
				ui.SidebarItem(c, "settings", nil, "Settings")
			}).Grow(1).Background(ui.Transparent)
			if nav.Changed() {
				a.navigated(a.view)
			}
			ui.Spacer(c)
			state := "Schedule active"
			if a.sched.Paused() {
				state = "Schedule paused"
			}
			ui.Text(c, state).FontSize(11).TextColor(t.TextMuted)
			if a.runtimeSnapshot().Backing {
				ui.Text(c, "Backing up…").FontSize(11).TextColor(t.Accent)
			}
		})

		ui.Column(c).Grow(1).Children(func() {
			switch a.view {
			case "sources":
				a.sourcesView(c, cfg)
			case "backups":
				a.backupsView(c, cfg)
			case "settings":
				a.settingsView(c, cfg)
			default:
				a.dashboardView(c, cfg)
			}
			if cfg.Settings.ActivateDucky && a.mascot != nil {
				a.mascot.mascotView(c)
			}
		})
	})
}
