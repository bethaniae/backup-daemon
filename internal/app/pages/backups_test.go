package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

func backupServices(t *testing.T) (*BackupsPage, *config.Repository, string, string) {
	t.Helper()
	svc, sec, _, state, capture := actionServices(t)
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
	return NewBackupsPage(svc), &cfg.Repositories[0], state, capture
}

func TestRestoreIntoNewFolderStartsWithoutConfirmation(t *testing.T) {
	p, repo, _, capture := backupServices(t)
	target := filepath.Join(t.TempDir(), "new-copy")
	p.restoreTo(*repo, "snap1", "s1", target)
	waitPageStatus(t, p.svc, func() string { return p.status.Get() }, "Copy complete.")
	if p.confirmRestore.Get() || p.pendingRestore != nil {
		t.Error("new target asked for confirmation")
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "restore snap1 --target "+target) {
		t.Fatalf("restore args = %q", data)
	}
}

func TestRestoreIntoEmptyFolderStartsWithoutConfirmation(t *testing.T) {
	p, repo, _, capture := backupServices(t)
	target := t.TempDir()
	p.restoreTo(*repo, "snap1", "s1", target)
	waitPageStatus(t, p.svc, func() string { return p.status.Get() }, "Copy complete.")
	if p.confirmRestore.Get() {
		t.Error("empty folder asked for confirmation")
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "restore snap1 --target "+target) {
		t.Fatalf("restore args = %q", data)
	}
}

func TestRestoreIntoNonEmptyFolderRequiresConfirmation(t *testing.T) {
	p, repo, _, capture := backupServices(t)
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "existing.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.restoreTo(*repo, "snap1", "s1", target)
	if !p.confirmRestore.Get() || p.pendingRestore == nil {
		t.Fatal("non-empty target did not prompt for confirmation")
	}
	if data, _ := os.ReadFile(capture); strings.Contains(string(data), "restore ") {
		t.Fatal("restore ran before confirmation")
	}

	// Cancel path: no restore command may run and no complete status remains.
	p.cancelPendingRestore()
	if p.confirmRestore.Get() || p.pendingRestore != nil {
		t.Error("pending restore was not cleared on cancel")
	}
	if got := p.status.Get(); got != "Restore cancelled." {
		t.Errorf("status = %q", got)
	}
	if data, _ := os.ReadFile(capture); strings.Contains(string(data), "restore ") {
		t.Fatal("restore ran after cancel")
	}

	// Confirm path runs the restore.
	p.restoreTo(*repo, "snap1", "s1", target)
	if !p.confirmRestore.Get() {
		t.Fatal("second restore did not prompt")
	}
	p.confirmRestoreOverwrite()
	waitPageStatus(t, p.svc, func() string { return p.status.Get() }, "Copy complete.")
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "restore snap1 --target "+target) {
		t.Fatalf("restore args = %q", data)
	}
}

func TestRestoreRejectsFileTarget(t *testing.T) {
	p, repo, _, capture := backupServices(t)
	target := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.restoreTo(*repo, "snap1", "s1", target)
	if got := p.status.Get(); !strings.Contains(got, "not a folder") {
		t.Fatalf("status = %q", got)
	}
	if data, _ := os.ReadFile(capture); strings.Contains(string(data), "restore ") {
		t.Fatal("restore ran for a file target")
	}
}

func TestRestoreCancellationDoesNotReportComplete(t *testing.T) {
	p, repo, state, capture := backupServices(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "$CAPTURE"
case "$1" in
  restore) touch "$STATE/restore-started"; sleep 30;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	svc := restic.New(script, filepath.Join(dir, "cache"))
	svc.ParentEnv = append(os.Environ(), "STATE="+state, "CAPTURE="+capture)
	p.svc.Restic = svc

	target := filepath.Join(t.TempDir(), "slow-copy")
	p.restoreTo(*repo, "snap1", "s1", target)
	waitForPath(t, filepath.Join(state, "restore-started"))
	p.svc.Host.Update(func() {
		if !p.snapBusy || p.restoreCancel == nil {
			t.Errorf("restore not busy while running: busy=%v cancel=%v", p.snapBusy, p.restoreCancel != nil)
		}
	})
	p.cancelRestore()
	waitPageStatus(t, p.svc, func() string { return p.status.Get() }, "Restore cancelled.")
	p.svc.Host.Update(func() {
		if p.snapBusy || p.restoreCancel != nil {
			t.Errorf("cancelled restore left busy state: busy=%v cancel=%v", p.snapBusy, p.restoreCancel != nil)
		}
		if strings.Contains(p.status.Get(), "Copy complete") {
			t.Errorf("cancelled restore reported complete: %q", p.status.Get())
		}
	})
}

func TestBackupsAlertExplainsOverwriteAndPaths(t *testing.T) {
	svc, _, _, _, _ := actionServices(t)
	p := NewBackupsPage(svc)
	p.confirmRestore.Set(true)
	tt := ui.NewTester(func() { p.View(svc.Config()) }, 1000, 700)
	if !tt.HasText("Copy into a folder that already has files?") {
		t.Errorf("alert title missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("original absolute path hierarchy") {
		t.Errorf("alert does not explain path hierarchy; texts: %q", tt.Texts())
	}
}
