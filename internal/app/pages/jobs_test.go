package pages

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
)

func jobsFixture() config.Config {
	return config.Config{
		Repositories: []config.Repository{{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"}},
		Jobs: []config.Job{{
			ID: "j1", Name: "Daily", RepositoryID: "r1",
			Enabled: true, ScheduleTime: config.NewDayTime(8, 30),
		}},
	}
}

func assertViewClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Errorf("signals read once in a view body: %v", untracked)
	}
	if writes := tt.OwnedWrites(); len(writes) > 0 {
		t.Errorf("signals written in a view body: %v", writes)
	}
}

func TestJobsRendersFixture(t *testing.T) {
	cfg := jobsFixture()
	p := NewJobsPage(nil)
	tt := ui.NewTester(func() { p.View(cfg) }, 900, 650)
	assertViewClean(t, tt)
	for _, want := range []string{"Jobs", "Daily", "Backup job", "New job", "Run now"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
}

// The list is sized from the row heights a List estimates before it has
// measured them: the button below it must not move once they are known.
func TestJobsNewButtonStaysPut(t *testing.T) {
	cfg := jobsFixture()
	p := NewJobsPage(nil)
	tt := ui.NewTester(func() { p.View(cfg) }, 900, 650)
	assertViewClean(t, tt)
	before, ok := tt.Find("New job")
	if !ok {
		t.Fatal("New job button not found")
	}
	tt.Frame()
	after, ok := tt.Find("New job")
	if !ok {
		t.Fatal("New job button not found after a frame")
	}
	if before.Y != after.Y {
		t.Errorf("New job button moved from y=%v to y=%v", before.Y, after.Y)
	}
}
