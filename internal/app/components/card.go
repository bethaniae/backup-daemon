package components

import "github.com/egoist/mygo/ui"

func Card(c *ui.Context, fn func()) ui.Element {
	t := c.Theme()
	return ui.Box(c).Padding(16).Radius(t.Radius * 2).Background(t.Surface).Children(fn)
}

