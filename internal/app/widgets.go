package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
)

func pageTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(22).Bold()
}

func card(c *ui.Context, fn func()) ui.Element {
	t := c.Theme()
	return ui.Box(c).Padding(16).Radius(t.Radius * 2).Background(t.Surface).Children(fn)
}

func muted(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted)
}

func errorText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(c.Theme().Danger)
}

func humanCount(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Minute {
		return fmt.Sprintf("%.0fs", d.Seconds())
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func localTime(t time.Time) string {
	return t.In(time.Local).Format("Jan 2, 15:04")
}

func repoName(cfg config.Config, id string) string {
	if r := cfg.FindRepository(id); r != nil {
		return r.Name
	}
	return "(missing source)"
}

// repoSelect is a drop-down of repositories keyed by ID, so duplicate
// names cannot confuse the choice.
func repoSelect(c *ui.Context, selected *string, repos []config.Repository) ui.Element {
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

func notesValue(r config.Repository) string {
	if r.Notes == nil {
		return ""
	}
	return *r.Notes
}

func joinTags(tags []string) string { return strings.Join(tags, ", ") }
