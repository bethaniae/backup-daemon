package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func sourcesErrorServices(t *testing.T, snapshotsStderr string) (*SourcesPage, *config.Repository, string, string) {
	t.Helper()
	svc, sec, _, state, capture := actionServices(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$CAPTURE"
case "$1" in
  snapshots) echo '` + snapshotsStderr + `' >&2; exit 1;;
  init) touch "$STATE/init"; echo "created restic repository";;
  *) exit 1;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	resticSvc := restic.New(script, filepath.Join(dir, "cache"))
	resticSvc.ParentEnv = append(os.Environ(), "STATE="+state, "CAPTURE="+capture)
	svc.Restic = resticSvc
	if err := sec.Set(config.RepoPasswordKey("r1"), "pw"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "R", LocalPath: "/data", Location: "/repo",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg := svc.Config()
	p := NewSourcesPage(svc)
	p.LoadRepo(cfg.Repositories[0])
	return p, &cfg.Repositories[0], state, capture
}

func TestTestRepoReportsClassifiedErrors(t *testing.T) {
	tests := []struct {
		name    string
		stderr  string
		want    string
		notWant string
	}{
		{
			"auth",
			"Fatal: wrong password or no key found",
			"Authentication failed: Fatal: wrong password or no key found",
			"Source not found",
		},
		{
			"connection",
			`Fatal: unable to open config file: Get "http://127.0.0.1:18080/repo/config": dial tcp 127.0.0.1:18080: connect: connection refused`,
			"Connection failed:",
			"Source not found",
		},
		{
			"tls",
			`Fatal: unable to open config file: Get "https://restic.example.com/repo/config": tls: failed to verify certificate: x509: certificate signed by unknown authority`,
			"Connection failed:",
			"Source not found",
		},
		{
			"other",
			"Fatal: unexpected repository failure",
			"Test failed: Fatal: unexpected repository failure",
			"Source not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _, _, _ := sourcesErrorServices(t, tt.stderr)
			p.testRepo()
			waitPageStatus(t, p.svc, func() string { return p.repoEditor.Status.Get() }, tt.want)
			if got := p.repoEditor.Status.Get(); strings.Contains(got, tt.notWant) {
				t.Errorf("status = %q, should not contain %q", got, tt.notWant)
			}
		})
	}
}

func TestInitRepoDoesNotRunAfterAuthError(t *testing.T) {
	p, _, state, capture := sourcesErrorServices(t, "Fatal: wrong password or no key found")
	p.initRepo()
	waitPageStatus(t, p.svc, func() string { return p.repoEditor.Status.Get() }, "Init failed")
	if got := p.repoEditor.Status.Get(); !strings.Contains(got, "wrong password") {
		t.Errorf("status = %q", got)
	}
	if _, err := os.Stat(filepath.Join(state, "init")); err == nil {
		t.Error("init command ran after an auth error")
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "init") {
			t.Fatalf("init command recorded after auth error:\n%s", data)
		}
	}
}
