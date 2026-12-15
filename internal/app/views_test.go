package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/app/pages"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

type testSecrets struct{}

func (testSecrets) Get(string) (string, error) { return "", config.ErrSecretNotFound }
func (testSecrets) Set(string, string) error   { return nil }
func (testSecrets) Delete(string) error        { return nil }
func (testSecrets) Available() (bool, bool, error) {
	return false, false, nil
}

func testApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	store, err := config.Open(dir, testSecrets{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	status := &lib.AppRuntime{}
	status.AttachHistory(store)
	a := &App{
		Services: &lib.Services{
			Store:   store,
			Restic:  restic.New("restic", dir),
			Secrets: testSecrets{},
			Paths:   store.Paths(),
			Host:    &lib.UiHost{},
			Status:  status,
		},
	}
	a.initUI()
	a.Resolver = lib.NewRepositoryResolver(store, testSecrets{})
	a.Sched = scheduler.New(scheduler.Options{Store: store})
	a.dashboard = pages.NewDashboardPage(pages.DashboardStore{
		Status:          a.status,
		Config:          a.Config,
		ConfigVersion:   a.configRev,
		WarningsVersion: a.configRev,
		SyncNow:         a.syncNow,
		Navigate:        a.navigate,
		Warnings:        store.Warnings,
	})
	a.sources = pages.NewSourcesPage(a.Services)
	a.jobs = pages.NewJobsPage(a.Services)
	a.backups = pages.NewBackupsPage(a.Services)
	a.explorer = pages.NewExplorerPage(a.Services, a.sources.SelectedID)
	a.settings = pages.NewSettingsPage(a.Services)
	a.SetResticProber(func() {
		a.Services.Go(a.checkRestic)
	})
	return a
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

func TestDashboardRendersEmpty(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(func() { a.dashboard.View() }, 700, 500)
	assertViewClean(t, tt)
	if !tt.HasText("Dashboard") {
		t.Fatalf("missing title; texts: %q", tt.Texts())
	}
	if !tt.HasText("No backups yet") {
		t.Errorf("missing empty state; texts: %q", tt.Texts())
	}
	if !tt.HasText("Sync new data now") {
		t.Errorf("missing sync button")
	}
}

func TestDashboardRendersBackupState(t *testing.T) {
	a := testApp(t)
	job := config.Job{ID: "j1", Name: "Daily Backup"}
	a.Status.Started(job)
	a.Status.Progress(job, restic.Progress{
		MessageType: "status",
		PercentDone: 0.42,
		TotalBytes:  100,
		BytesDone:   42,
		TotalFiles:  10,
		FilesDone:   4,
		CurrentFile: "/data/report.pdf",
	})
	a.publishStatus()

	tt := ui.NewTester(func() { a.dashboard.View() }, 700, 500)
	assertViewClean(t, tt)
	if !tt.HasText("Backing up Daily Backup…") {
		t.Errorf("missing progress title; texts: %q", tt.Texts())
	}
	if !tt.HasText("4 / 10 files — report.pdf") {
		t.Errorf("missing progress detail; texts: %q", tt.Texts())
	}
}

func TestDashboardWarningsAreReactive(t *testing.T) {
	a := testApp(t)
	warnings := []string{"initial warning"}
	warningsSig := ui.NewSignal(0)
	dash := pages.NewDashboardPage(pages.DashboardStore{
		Status:          a.status,
		Config:          a.Config,
		ConfigVersion:   a.configRev,
		WarningsVersion: warningsSig,
		Warnings:        func() []string { return warnings },
	})
	tt := ui.NewTester(func() { dash.View() }, 700, 500)
	assertViewClean(t, tt)
	if !tt.HasText("initial warning") {
		t.Fatalf("initial warning missing: %q", tt.Texts())
	}
	warnings = []string{"updated warning"}
	warningsSig.Update(func(v int) int { return v + 1 })
	tt.Frame()
	if !tt.HasText("updated warning") {
		t.Errorf("updated warning not rendered: %q", tt.Texts())
	}
	if tt.HasText("initial warning") {
		t.Errorf("stale warning remained: %q", tt.Texts())
	}
}

func TestSourcesRendersFixture(t *testing.T) {
	a := testApp(t)
	err := a.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "My Source", LocalPath: "/data", Location: "rest:https://example.com/repo/",
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func() { a.sources.View(a.Config()) }, 900, 650)
	assertViewClean(t, tt)
	for _, want := range []string{"Sources", "My Source", "Source details", "New source", "Password"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
}
