package components

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/styles"
	"github.com/bethaniae/backup-daemon/internal/config"
)

// RepoSelect is a drop-down of repositories keyed by ID, so duplicate
// names cannot confuse the choice.
func RepoSelect(selected *ui.Signal[string], repos []config.Repository) ui.Element {
	sel := ui.SelectBase(selected)
	sel.Trigger.Label("Source").Style(styles.SelectTrigger).Children(func() {
		ui.Text(func() string {
			id := selected.Get()
			for _, r := range repos {
				if r.ID == id {
					return r.Name
				}
			}
			return "Choose a source"
		}).Style(styles.SelectLabel)
		ui.Text("▾").Style(styles.SelectChevron)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(styles.SelectPopup)
		for _, r := range repos {
			sel.Item(r.ID).Label(r.Name).Style(styles.SelectOption).Children(func() {
				ui.Text(r.Name).Style(styles.SelectOptionTitle)
				if r.Location != "" {
					ui.Text(lib.RedactLocation(r.Location)).Style(styles.SelectOptionMeta)
				}
			})
		}
	})
	return sel.Trigger
}
