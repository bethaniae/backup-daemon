package components

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/styles"
)

func Card(fn func()) ui.Element {
	return ui.Box().Style(styles.Card).Children(fn)
}
