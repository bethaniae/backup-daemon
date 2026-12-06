package components

import (
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/egoist/mygo/ui"
)

// repoSelect is a drop-down of repositories keyed by ID, so duplicate
// names cannot confuse the choice.
func RepoSelect(c *ui.Context, selected *string, repos []config.Repository) ui.Element {
	t := c.Theme()
	sel := ui.SelectBase(c, selected)
	sel.Trigger.Padding(6, 10).Radius(t.Radius).Border(1, t.Border).Background(t.Surface).Children(func() {
		name := "Choose a source"
		for _, r := range repos {
			if r.ID == *selected {
				name = r.Name
				break
			}
		}
		ui.Text(c, name).Grow(1)
		ui.Text(c, "▾").TextColor(t.TextMuted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Padding(4).Radius(t.Radius*2).Background(t.Surface).Border(1, t.Border)
		for _, r := range repos {
			item := sel.Item(r.ID).Padding(4, 10).Radius(t.Radius)
			if item.Highlighted() {
				item.Background(t.Accent).TextColor(t.AccentText)
			}
			item.Children(func() {
				ui.Text(c, r.Name).SingleLine()
				if r.Location != "" {
					ui.Text(c, r.Location).FontSize(11).TextColor(t.TextMuted).SingleLine()
				}
			})
		}
	})
	return sel.Trigger
}
