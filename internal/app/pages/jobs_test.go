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

func TestJobsRendersFixture(t *testing.T) {
	cfg := jobsFixture()
	p := NewJobsPage(nil)
	tt := ui.NewTester(func(c *ui.Context) { p.View(c, cfg) }, 900, 650)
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
	tt := ui.NewTester(func(c *ui.Context) { p.View(c, cfg) }, 900, 650)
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
