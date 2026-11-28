package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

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

func actionApp(t *testing.T) (*App, *memSecrets, *fakeNotifier, string, string) {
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
	a := &App{
		services: &services{
			store: store, restic: svc, secrets: sec, notifier: notif,
			paths: store.Paths(), host: &uiHost{}, status: &appRuntime{},
		},
		nav: "sources",
	}
	a.resolver = repositoryResolver{store: store, secrets: sec}
	a.sched = scheduler.New(scheduler.Options{
		Store: store, Runner: svc, Notifier: notif,
		Resolver: a.resolver.Resolve,
	})
	a.sources = newSourcesPage(a.services)
	a.backups = newBackupsPage(a.services)
	a.settings = newSettingsPage(a.services)
	return a, sec, notif, state, capture
}

func TestSaveRepoStoresSecret(t *testing.T) {
	a, sec, _, _, _ := actionApp(t)
	a.sources.repoEditor = repoEditor{
		Loaded: true, Name: "My Source", LocalPath: "/data",
		Location: "rest:https://example.com/repo/", Password: "secret",
		RestUsername: "backup", RestPassword: "restsecret",
	}
	a.sources.saveRepo()
	cfg := a.config()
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
	if a.sources.repoEditor.Status != "Saved." {
		t.Errorf("status = %q", a.sources.repoEditor.Status)
	}
	if repo.ID == "" {
		t.Error("new source has no ID")
	}
}

func TestSaveRepoFallsBackWhenKeyringUnavailable(t *testing.T) {
	a, sec, _, _, _ := actionApp(t)
	sec.disabled = true
	a.sources.repoEditor = repoEditor{Loaded: true, Name: "Fallback", LocalPath: "/data", Location: "/repo", Password: "keepme"}
	a.sources.saveRepo()
	repo := a.config().Repositories[0]
	if repo.Password != "keepme" {
		t.Errorf("password = %q, want plaintext fallback", repo.Password)
	}
}

func TestTestRepo(t *testing.T) {
	a, _, _, state, _ := actionApp(t)
	if err := os.WriteFile(filepath.Join(state, "init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = a.store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	a.sources.loadRepo(a.config().Repositories[0])
	a.sources.testRepo()
	waitStatus(t, a, func() string { return a.sources.repoEditor.Status }, "Connection OK")
}

func TestTestRepoNotInitialized(t *testing.T) {
	a, _, _, _, _ := actionApp(t)
	if err := a.secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = a.store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	a.sources.loadRepo(a.config().Repositories[0])
	a.sources.testRepo()
	waitStatus(t, a, func() string { return a.sources.repoEditor.Status }, "Source not found")
}

func TestInitRepo(t *testing.T) {
	a, _, notif, state, _ := actionApp(t)
	if err := a.secrets.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	_ = a.store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo"})
		return nil
	})
	a.sources.loadRepo(a.config().Repositories[0])
	a.sources.initRepo()
	waitStatus(t, a, func() string { return a.sources.repoEditor.Status }, "Source initialized")
	if _, err := os.Stat(filepath.Join(state, "init")); err != nil {
		t.Error("init did not run:", err)
	}
	if notif.last() != "Source" {
		t.Errorf("notification = %q", notif.last())
	}
}

func TestRunJobNow(t *testing.T) {
	a, sec, notif, state, capture := actionApp(t)
	if err := os.WriteFile(filepath.Join(state, "init"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	sec.Set(config.RepoPasswordKey("r1"), "pw")
	_ = a.store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{ID: "r1", Name: "R", LocalPath: dataDir, Location: "/repo"})
		c.Jobs = append(c.Jobs, config.Job{ID: "j1", Name: "Daily", RepositoryID: "r1", Enabled: true, ScheduleTime: config.NewDayTime(8, 30)})
		return nil
	})
	a.sources.loadJob(a.config().Jobs[0])
	a.sources.jobEditor.Excludes = "*.tmp"
	a.sources.jobEditor.Tags = "daily, e2e"
	a.sources.saveJob()
	a.sources.runJobNow()

	select {
	case title := <-notif.ch:
		if title != "Manual sync complete" {
			t.Fatalf("notification = %q", title)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backup did not finish")
	}
	cfg := a.config()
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

func waitStatus(t *testing.T, a *App, status func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got string
		a.host.mu.Lock()
		got = status()
		a.host.mu.Unlock()
		if strings.Contains(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q, want it to contain %q", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCheckResticMissing(t *testing.T) {
	a, _, _, _, _ := actionApp(t)
	a.restic = restic.New(filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir())
	a.checkRestic()
	state := a.status.Snapshot()
	if !state.ResticMissing {
		t.Fatalf("expected restic to be reported missing: %+v", state)
	}
	if !strings.Contains(state.Status, "restic not found") {
		t.Errorf("status = %q", state.Status)
	}
}

func TestNormalizeLocation(t *testing.T) {
	if got := normalizeLocation("https://restic.example.com/repo/"); got != "rest:https://restic.example.com/repo/" {
		t.Errorf("normalizeLocation = %q", got)
	}
	if got := normalizeLocation("rest:https://x/y"); got != "rest:https://x/y" {
		t.Errorf("normalizeLocation changed a rest: URL: %q", got)
	}
	if !isValidRepositoryLocation("backups/repo") || !isValidRepositoryLocation("rest:https://x/y") {
		t.Error("valid locations rejected")
	}
	if isValidRepositoryLocation("  ") {
		t.Error("empty location accepted")
	}
}
