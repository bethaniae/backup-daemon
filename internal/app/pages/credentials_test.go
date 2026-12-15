package pages

import (
	"errors"
	"strings"
	"testing"

	"github.com/bethaniae/backup-daemon/internal/config"
)

func TestSaveRepoFailedSecretWriteDoesNotLeaveStalePassword(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	_ = sec.Set(config.RepoPasswordKey("r1"), "oldpassword")
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "Existing", LocalPath: "/data", Location: "/repo",
		})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.repoEditor.Password.Set("newpassword")
	sec.setErr = errors.New("keyring write denied")
	p.SaveRepo()

	repo := svc.Config().Repositories[0]
	if repo.Password != "newpassword" {
		t.Fatalf("plaintext fallback = %q, want newpassword", repo.Password)
	}
	if _, ok := sec.m[config.RepoPasswordKey("r1")]; ok {
		t.Fatal("stale credential-store entry survived the failed update")
	}
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "keyring write denied") {
		t.Errorf("status = %q, want the credential-store error", got)
	}
	if got := svc.Status.Snapshot().KeyringWarning; !strings.Contains(got, "keyring write denied") {
		t.Errorf("keyring warning = %q, want the credential-store error", got)
	}
	resolved, err := svc.Resolver.Resolve(repo)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Password != "newpassword" {
		t.Errorf("resolved password = %q, want newpassword", resolved.Password)
	}
}

func TestClearRepoPassword(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	_ = sec.Set(config.RepoPasswordKey("r1"), "secret")
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo", Password: "fallback",
		})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.ClearRepoPassword()

	repo := svc.Config().Repositories[0]
	if repo.Password != "" {
		t.Errorf("plaintext password = %q, want cleared", repo.Password)
	}
	if _, ok := sec.m[config.RepoPasswordKey("r1")]; ok {
		t.Error("credential-store password was not cleared")
	}
	if got := p.repoEditor.Password.Get(); got != "" {
		t.Errorf("editor password = %q, want cleared", got)
	}
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "cleared") {
		t.Errorf("status = %q", got)
	}
}

func TestClearRESTPassword(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	_ = sec.Set(config.RepoRESTPasswordKey("r1"), "restsecret")
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "R", LocalPath: "/data",
			Location:     "rest:https://alice:embedded@example.com/repo/",
			RestUsername: "alice", RestPassword: "restfallback",
		})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.ClearRESTPassword()

	repo := svc.Config().Repositories[0]
	if repo.RestPassword != "" {
		t.Errorf("plaintext REST password = %q, want cleared", repo.RestPassword)
	}
	if repo.Location != "rest:https://example.com/repo/" {
		t.Errorf("location = %q, want embedded credentials stripped", repo.Location)
	}
	if _, ok := sec.m[config.RepoRESTPasswordKey("r1")]; ok {
		t.Error("credential-store REST password was not cleared")
	}
	if got := p.repoEditor.RestPassword.Get(); got != "" {
		t.Errorf("editor REST password = %q, want cleared", got)
	}
	if got := p.repoEditor.Location.Get(); strings.Contains(got, "embedded") {
		t.Errorf("editor location still has embedded password: %q", got)
	}
}

func TestClearPasswordFailsWhenStoreFails(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	_ = sec.Set(config.RepoPasswordKey("r1"), "secret")
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo", Password: "fallback",
		})
		return nil
	})
	sec.deleteErr = errors.New("keyring locked")
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.ClearRepoPassword()

	if got := svc.Config().Repositories[0].Password; got != "fallback" {
		t.Errorf("plaintext password = %q, want preserved on failure", got)
	}
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "keyring locked") {
		t.Errorf("status = %q, want error", got)
	}
}
