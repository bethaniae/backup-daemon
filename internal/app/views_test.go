package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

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
	a := &App{
		services: &services{
			store:   store,
			restic:  restic.New("restic", dir),
			secrets: testSecrets{},
			paths:   store.Paths(),
			host:    &uiHost{},
			status:  &appRuntime{},
		},
		nav: "dashboard",
	}
	a.resolver = repositoryResolver{store: store, secrets: testSecrets{}}
	a.sched = scheduler.New(scheduler.Options{Store: store})
	a.sources = newSourcesPage(a.services)
	a.backups = newBackupsPage(a.services)
	a.settings = newSettingsPage(a.services)
	return a
}

func TestDashboardRendersEmpty(t *testing.T) {
	a := testApp(t)
	tt := ui.NewTester(func(c *ui.Context) { a.dashboardView(c, a.config()) }, 700, 500)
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
	a.status.mu.Lock()
	a.status.backing = true
	a.status.backingJob = "Daily Backup"
	a.status.progress.PercentDone = 0.42
	a.status.progress.TotalBytes = 100
	a.status.progress.BytesDone = 42
	a.status.progress.TotalFiles = 10
	a.status.progress.FilesDone = 4
	a.status.progress.CurrentFile = "/data/report.pdf"
	a.status.progressSet = true
	a.status.mu.Unlock()

	tt := ui.NewTester(func(c *ui.Context) { a.dashboardView(c, a.config()) }, 700, 500)
	if !tt.HasText("Backing up Daily Backup…") {
		t.Errorf("missing progress title; texts: %q", tt.Texts())
	}
	if !tt.HasText("4 / 10 files — report.pdf") {
		t.Errorf("missing progress detail; texts: %q", tt.Texts())
	}
}

func TestSourcesRendersFixture(t *testing.T) {
	a := testApp(t)
	err := a.store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "My Source", LocalPath: "/data", Location: "rest:https://example.com/repo/",
		})
		c.Jobs = append(c.Jobs, config.Job{
			ID: "j1", Name: "Daily Backup", RepositoryID: "r1",
			Enabled: true, ScheduleTime: config.NewDayTime(8, 30),
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) { a.sources.view(c, a.config()) }, 900, 650)
	for _, want := range []string{"Sources", "My Source", "Daily Backup", "Source details", "Backup job"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
}

func TestSettingsRendersDefaults(t *testing.T) {
	a := testApp(t)
	// Avoid the asynchronous restic version probe in a headless test; the
	// async path is exercised through Window.Update in the real app.
	a.settings.editor = settingsEditor{Loaded: true, ResticPath: "restic", Notifications: true, ResticVersion: "restic 0.18.1"}
	tt := ui.NewTester(func(c *ui.Context) { a.settings.view(c, a.config()) }, 800, 700)
	for _, want := range []string{"Settings", "restic binary", "Show notifications", "Start Backup Manager when I log in", "Activate Ducky"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
}
