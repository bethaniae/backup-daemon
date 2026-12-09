package components

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/styles"
)

func Muted(text string) ui.Element {
	return ui.Text(text).Style(styles.Muted)
}

func ErrorText(text string) ui.Element {
	return ui.Text(text).Style(styles.Danger)
}
