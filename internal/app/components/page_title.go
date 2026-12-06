package components

import "github.com/egoist/mygo/ui"

func PageTitle(c *ui.Context, title string) {
	ui.Text(c, title).FontSize(22).Bold()
}
