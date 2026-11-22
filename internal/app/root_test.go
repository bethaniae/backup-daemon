package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRootRendersAllNavItems(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.rootView, 900, 600)
	t.Logf("texts: %q", tt.Texts())
	for _, want := range []string{"Dashboard", "Sources", "Backups", "Settings"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
}
