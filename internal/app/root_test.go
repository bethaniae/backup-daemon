package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRootPauseControlInWindow(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.rootView, 900, 600)
	assertViewClean(t, tt)
	if err := tt.Click("Pause schedule"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.Sched.Paused() || !a.paused.Get() {
		t.Fatalf("scheduler not paused: sched=%v signal=%v", a.Sched.Paused(), a.paused.Get())
	}
	if !tt.HasText("Resume schedule") || !tt.HasText("Schedule paused") {
		t.Errorf("paused controls not shown: %q", tt.Texts())
	}
	if !a.Store.Snapshot().Settings.SchedulePaused {
		t.Error("pause state was not persisted")
	}
	if err := tt.Click("Resume schedule"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Sched.Paused() || a.Store.Snapshot().Settings.SchedulePaused {
		t.Error("pause state not cleared")
	}
}

func TestRootRendersAllNavItems(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.rootView, 900, 600)
	assertViewClean(t, tt)
	t.Logf("texts: %q", tt.Texts())
	for _, want := range []string{"Dashboard", "Sources", "Backups", "Settings"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
}

// TestRootNavigates checks the retained root: the sidebar changes one signal,
// and the page subtree is made again from it.
func TestRootNavigates(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(a.rootView, 900, 600)
	assertViewClean(t, tt)
	if !tt.HasText("Welcome to Backup Manager.") {
		t.Fatalf("dashboard not shown; texts: %q", tt.Texts())
	}
	if err := tt.Click("Sources"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Sources", "Source details", "New source"} {
		if !tt.HasText(want) {
			t.Errorf("after choosing Sources, missing %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("restic binary") {
		t.Errorf("after choosing Settings, missing the form; texts: %q", tt.Texts())
	}
}
