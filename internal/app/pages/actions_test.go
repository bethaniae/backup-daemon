package pages

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethaniae/backup-daemon/internal/app/lib"
	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

type memSecrets struct {
	mu       sync.Mutex
	m        map[string]string
	disabled bool
}

func (s *memSecrets) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disabled {
		return "", config.ErrSecretNotFound
	}
	v, ok := s.m[key]
	if !ok {
		return "", config.ErrSecretNotFound
	}
	return v, nil
}

func (s *memSecrets) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.disabled {
		return os.ErrPermission
	}
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = value
	return nil
}

func (s *memSecrets) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}

func (s *memSecrets) Available() (bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.disabled, true, nil
}

type fakeNotifier struct {
	mu     sync.Mutex
	titles []string
	ch     chan string
}

func (n *fakeNotifier) Show(title, body string, isError bool) {
	n.mu.Lock()
	n.titles = append(n.titles, title)
	n.mu.Unlock()
	if n.ch != nil {
		select {
		case n.ch <- title:
		default:
		}
	}
}

func (n *fakeNotifier) SetEnabled(bool) {}

func (n *fakeNotifier) last() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.titles) == 0 {
		return ""
	}
	return n.titles[len(n.titles)-1]
}

// actionServices wires the page services against a fake restic executable.
func actionServices(t *testing.T) (*lib.Services, *memSecrets, *fakeNotifier, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	capture := filepath.Join(dir, "capture")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$CAPTURE"
case "$1" in
  version) echo "restic 0.18.1";;
  snapshots) if [ -f "$STATE/init" ]; then echo "[]"; else echo "Fatal: unable to open config file" >&2; exit 1; fi;;
  init) touch "$STATE/init"; echo "created restic repository";;
  backup) echo '{"message_type":"summary","data_added":42,"files_new":1}';;
  restore) :;;
  ls) echo '{"path":"/data/file.txt"}';;
  check) :;;
  *) echo "unknown command" >&2; exit 1;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	sec := &memSecrets{}
	store, err := config.Open(dir, sec, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := restic.New(script, filepath.Join(dir, "cache"))
	svc.ParentEnv = append(os.Environ(), "STATE="+state, "CAPTURE="+capture)
	notif := &fakeNotifier{ch: make(chan string, 8)}
	services := &lib.Services{
		Store: store, Restic: svc, Secrets: sec, Notifier: notif,
		Paths: store.Paths(), Host: &lib.UiHost{}, Status: &lib.AppRuntime{},
	}
	services.Resolver = lib.NewRepositoryResolver(store, sec)
	services.Sched = scheduler.New(scheduler.Options{
		Store: store, Runner: svc, Notifier: notif,
		Resolver: services.Resolver.Resolve,
	})
	return services, sec, notif, state, capture
}

func TestSaveRepoStoresSecret(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	changed := 0
	svc.SetConfigChanged(func() { changed++ })
	p := NewSourcesPage(svc)
	p.repoEditor.Loaded = true
	p.repoEditor.Name.Set("My Source")
	p.repoEditor.LocalPath.Set("/data")
	p.repoEditor.Location.Set("rest:https://example.com/repo/")
	p.repoEditor.Password.Set("secret")
	p.repoEditor.RestUsername.Set("backup")
	p.repoEditor.RestPassword.Set("restsecret")
	p.SaveRepo()
	cfg := svc.Config()
	if len(cfg.Repositories) != 1 {
		t.Fatalf("repositories = %d", len(cfg.Repositories))
	}
	repo := cfg.Repositories[0]
	if repo.Password != "" || repo.RestPassword != "" {
		t.Errorf("plaintext secrets left in config: %+v", repo)
	}
	if sec.m[config.RepoPasswordKey(repo.ID)] != "secret" {
		t.Error("repository password not stored in the credential store")
	}
	if sec.m[config.RepoRESTPasswordKey(repo.ID)] != "restsecret" {
		t.Error("REST password not stored in the credential store")
	}
	if got := p.repoEditor.Status.Get(); got != "Saved." {
		t.Errorf("status = %q", got)
	}
	if repo.ID == "" {
		t.Error("new source has no ID")
	}
	if changed == 0 {
		t.Error("saving a source did not tell the shell that config.json changed")
	}
}

func TestSaveRepoFallsBackWhenKeyringUnavailable(t *testing.T) {
	svc, sec, _, _, _ := actionServices(t)
	sec.disabled = true
	p := NewSourcesPage(svc)
	p.repoEditor.Loaded = true
	p.repoEditor.Name.Set("Fallback")
	p.repoEditor.LocalPath.Set("/data")
	p.repoEditor.Location.Set("/repo")
	p.repoEditor.Password.Set("keepme")
	p.SaveRepo()
	repo := svc.Config().Repositories[0]
	if repo.Password != "keepme" {
		t.Errorf("password = %q, want plaintext fallback", repo.Password)
	}
}

func TestTestRepo(t *testing.T) {
	svc, _, _, state, _ := actionServices(t)
	if err := os.WriteFile(filepath.Join(state, "init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.Secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.testRepo()
	waitPageStatus(t, svc, func() string { return p.repoEditor.Status.Get() }, "Connection OK")
}

func TestTestRepoNotInitialized(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	if err := svc.Secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.testRepo()
	waitPageStatus(t, svc, func() string { return p.repoEditor.Status.Get() }, "Source not found")
}

func TestInitRepo(t *testing.T) {
	svc, _, notif, state, _ := actionServices(t)
	if err := svc.Secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	p := NewSourcesPage(svc)
	p.LoadRepo(svc.Config().Repositories[0])
	p.initRepo()
	waitPageStatus(t, svc, func() string { return p.repoEditor.Status.Get() }, "Source initialized")
	if _, err := os.Stat(filepath.Join(state, "init")); err != nil {
		t.Error("init did not run:", err)
	}
	if notif.last() != "Source" {
		t.Errorf("notification = %q", notif.last())
	}
}

func TestRunJobNow(t *testing.T) {
	svc, sec, notif, state, capture := actionServices(t)
	if err := os.WriteFile(filepath.Join(state, "init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	_ = sec.Set(config.RepoPasswordKey("r1"), "pw")
	_ = svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: dataDir, Location: "/repo"})
		c.Jobs = append(c.Jobs, config.Job{ID: "j1", Name: "Daily", RepositoryID: "r1", Enabled: true, ScheduleTime: config.NewDayTime(8, 30)})
		return nil
	})
	p := NewJobsPage(svc)
	p.SelectJob(svc.Config().Jobs[0])
	p.jobEditor.Excludes.Set("*.tmp")
	p.jobEditor.Tags.Set("daily, e2e")
	p.SaveJob()
	p.RunJobNow()

	select {
	case title := <-notif.ch:
		if title != "Manual sync complete" {
			t.Fatalf("notification = %q", title)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backup did not finish")
	}
	cfg := svc.Config()
	if cfg.Jobs[0].LastRunUTC == nil || cfg.Jobs[0].LastSuccessUTC == nil {
		t.Errorf("run timestamps not saved: %+v", cfg.Jobs[0])
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	args := string(data)
	for _, want := range []string{"backup", "--exclude *.tmp", "--tag daily", "--tag e2e", dataDir} {
		if !strings.Contains(args, want) {
			t.Errorf("restic args missing %q:\n%s", want, args)
		}
	}
}

func waitPageStatus(t *testing.T, svc *lib.Services, status func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got string
		svc.Host.Update(func() { got = status() })
		if strings.Contains(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q, want it to contain %q", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
