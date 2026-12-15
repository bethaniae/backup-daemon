package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
)

func newTestRepoEditor(p *SourcesPage, name, location, password string) {
	p.repoEditor.Loaded = true
	p.repoEditor.Name.Set(name)
	p.repoEditor.LocalPath.Set("/data")
	p.repoEditor.Location.Set(location)
	p.repoEditor.Password.Set(password)
}

func TestSaveRepoRequiresPasswordForNewSource(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	p := NewSourcesPage(svc)
	newTestRepoEditor(p, "New", "rest:https://example.com/repo/", "")
	p.SaveRepo()

	if got := p.repoEditor.Status.Get(); got != "Enter the repository password." {
		t.Fatalf("status = %q", got)
	}
	if len(svc.Config().Repositories) != 0 {
		t.Fatal("source was saved without a password")
	}
	if len(sec.m) != 0 {
		t.Fatalf("secret store was modified on validation failure: %v", sec.m)
	}
	if p.repoEditor.ID != "" {
		t.Fatalf("editor ID was assigned on validation failure: %q", p.repoEditor.ID)
	}
}

func TestSaveRepoRepeatedSavesDoNotAccumulateStatus(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	p := NewSourcesPage(svc)
	newTestRepoEditor(p, "New", "/repo", "secret")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Fatalf("first status = %q", got)
	}
	p.repoEditor.Name.Set("Renamed")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Fatalf("second status = %q, want Saved.", got)
	}
	if got := svc.Config().Repositories[0].Name; got != "Renamed" {
		t.Errorf("name = %q", got)
	}
}

func TestSaveRepoValidationRetryReplacesStatus(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	p := NewSourcesPage(svc)
	newTestRepoEditor(p, "", "/repo", "secret")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "required") {
		t.Fatalf("status = %q", got)
	}
	p.repoEditor.Name.Set("Now valid")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Fatalf("status after retry = %q, want Saved.", got)
	}
}

func TestSaveRepoAllowsEmptyPasswordForExistingSource(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	if err := sec.Set(config.RepoPasswordKey("r1"), "stored"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "Existing", LocalPath: "/data", Location: "/repo",
		})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.repoEditor.Name.Set("Renamed")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Fatalf("status = %q (keyring password should be kept)", got)
	}
	if got := sec.m[config.RepoPasswordKey("r1")]; got != "stored" {
		t.Errorf("stored password = %q, want unchanged", got)
	}
}

func breakConfigPath(t *testing.T, svc *lib.Services) {
	t.Helper()
	if err := os.Remove(svc.Paths.Config); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(svc.Paths.Config, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestSaveRepoStoreFailureRollsBackSecretsAndID(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	if err := sec.Set(config.RepoRESTPasswordKey("r1"), "oldrest"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "Existing", LocalPath: "/data", Location: "rest:https://example.com/repo/",
		})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.repoEditor.Password.Set("newrepo")
	p.repoEditor.RestPassword.Set("newrest")
	breakConfigPath(t, svc)
	p.SaveRepo()

	if got := p.repoEditor.Status.Get(); !strings.HasPrefix(got, "Save failed:") {
		t.Fatalf("status = %q, want save failure", got)
	}
	if p.repoEditor.ID != "r1" {
		t.Errorf("editor ID = %q", p.repoEditor.ID)
	}
	if got := sec.m[config.RepoPasswordKey("r1")]; got != "" {
		t.Errorf("new repository password left after rollback: %q", got)
	}
	if got := sec.m[config.RepoRESTPasswordKey("r1")]; got != "oldrest" {
		t.Errorf("REST password = %q, want oldrest restored", got)
	}
}

func TestSaveRepoStoreFailureNewSourceLeavesNoSecrets(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	p := NewSourcesPage(svc)
	newTestRepoEditor(p, "New", "rest:https://alice:pass@example.com/repo/", "secret")
	breakConfigPath(t, svc)
	p.SaveRepo()

	if got := p.repoEditor.Status.Get(); !strings.HasPrefix(got, "Save failed:") {
		t.Fatalf("status = %q", got)
	}
	if p.repoEditor.ID != "" {
		t.Errorf("editor ID assigned after failed save: %q", p.repoEditor.ID)
	}
	if len(sec.m) != 0 {
		t.Errorf("secrets left after failed save: %v", sec.m)
	}
}

func TestSaveRepoNormalizesPathsAndValidatesCA(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewSourcesPage(svc)
	newTestRepoEditor(p, "New", "https://example.com/repo/", "secret")
	p.repoEditor.LocalPath.Set(" ~/docs ")
	p.repoEditor.CACertPath.Set(" " + ca + " ")
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Fatalf("status = %q", got)
	}
	repo := svc.Config().Repositories[0]
	if want := filepath.Join(home, "docs"); repo.LocalPath != want {
		t.Errorf("LocalPath = %q, want %q", repo.LocalPath, want)
	}
	if repo.Location != "rest:https://example.com/repo/" {
		t.Errorf("Location = %q", repo.Location)
	}
	if repo.CACertPath != ca {
		t.Errorf("CACertPath = %q", repo.CACertPath)
	}

	p.repoEditor.CACertPath.Set(filepath.Join(t.TempDir(), "missing.pem"))
	p.SaveRepo()
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "does not exist") {
		t.Errorf("status = %q, want missing CA error", got)
	}
}

func TestNewRepoPrefillNormalizesRESTURL(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Settings.RESTURL = "  rest:rest:https://alice:secret@example.com/repo  "
		return nil
	})
	p := NewSourcesPage(svc)
	p.NewRepo()
	if got := p.repoEditor.Location.Get(); got != "rest:https://example.com/repo/" {
		t.Errorf("location = %q", got)
	}
	if got := p.repoEditor.RestUsername.Get(); got != "alice" {
		t.Errorf("username = %q", got)
	}
	if got := p.repoEditor.RestPassword.Get(); got != "secret" {
		t.Errorf("password = %q", got)
	}
}
