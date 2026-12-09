package pages

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
)

func TestSettingsRendersDefaults(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Open(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	editor := newSettingsEditor()
	// Loaded skips the asynchronous restic version probe in a headless
	// test; the async path is exercised in the real app.
	editor.Loaded = true
	editor.ResticPath.Set("restic")
	editor.Notifications.Set(true)
	editor.ResticVersion.Set("restic 0.18.1")
	p := &SettingsPage{
		svc:    &lib.Services{Store: store, Status: &lib.AppRuntime{}},
		editor: editor,
	}
	tt := ui.NewTester(func() { p.View(store.Snapshot()) }, 800, 700)
	assertViewClean(t, tt)
	for _, want := range []string{"Settings", "restic binary", "Show notifications", "Start Backup Manager when I log in", "Activate Ducky"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
}
