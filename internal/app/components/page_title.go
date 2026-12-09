package components

import (
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/styles"
)

func PageTitle(title string) {
	ui.Text(title).Style(styles.PageTitle)
}
