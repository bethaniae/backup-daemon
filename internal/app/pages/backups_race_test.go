package pages

import (
	"context"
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
)

func delayedBackupsServices(t *testing.T) (*lib.Services, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "restic")
	body := `#!/bin/sh
case "$1" in
  snapshots)
    echo x >> "$STATE/snapshots-calls"
    n=$(wc -l < "$STATE/snapshots-calls" | tr -d ' ')
    touch "$STATE/snap-started-$n"
    while [ ! -f "$STATE/snap-go-$n" ]; do sleep 0.01; done
    if [ -f "$STATE/snap-out-$n" ]; then cat "$STATE/snap-out-$n"; else echo '[]'; fi
    touch "$STATE/snap-done-$n"
    ;;
  ls)
    snap="$3"
    if [ -f "$STATE/delay-ls-$snap" ]; then
      touch "$STATE/ls-started-$snap"
      while [ ! -f "$STATE/ls-go-$snap" ]; do sleep 0.01; done
    fi
    if [ -f "$STATE/nodes-$snap" ]; then cat "$STATE/nodes-$snap"; fi
    touch "$STATE/ls-done-$snap"
    ;;
  restore)
    snap="$2"
    touch "$STATE/restore-started-$snap"
    while [ ! -f "$STATE/restore-go-$snap" ]; do sleep 0.01; done
    touch "$STATE/restore-done-$snap"
    ;;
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
	_ = sec.Set(config.RepoPasswordKey("r1"), "pw")
	_ = sec.Set(config.RepoPasswordKey("r2"), "pw")
	if err := store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories,
			config.Repository{ID: "r1", Name: "One", LocalPath: "/data", Location: "/repo1"},
			config.Repository{ID: "r2", Name: "Two", LocalPath: "/data2", Location: "/repo2"},
		)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := restic.New(script, filepath.Join(dir, "cache"))
	svc.ParentEnv = append(os.Environ(), "STATE="+state)
	ctx, cancel := context.WithCancel(context.Background())
	services := &lib.Services{
		Store: store, Restic: svc, Secrets: sec, Ctx: ctx,
		Paths: store.Paths(), Host: &lib.UiHost{}, Status: &lib.AppRuntime{},
	}
	services.Resolver = lib.NewRepositoryResolver(store, sec)
	t.Cleanup(func() {
		cancel()
		services.StopWork(3 * time.Second)
	})
	return services, state
}

func writeStateFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitBackups(t *testing.T, svc *lib.Services, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		svc.Host.Update(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition was not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBackupsRefreshDuringLoadDropsStaleSnapshots(t *testing.T) {
	svc, state := delayedBackupsServices(t)
	p := NewBackupsPage(svc)
	svc.Host.Update(func() { p.Ensure(svc.Config()) })
	waitForPath(t, filepath.Join(state, "snap-started-1"))

	writeStateFile(t, filepath.Join(state, "snap-out-1"), `[{"id":"s1","time":"2025-01-01T00:00:00Z"}]`)
	writeStateFile(t, filepath.Join(state, "snap-out-2"), `[{"id":"s2","time":"2025-01-02T00:00:00Z"}]`)
	svc.Host.Update(p.Refresh)
	waitForPath(t, filepath.Join(state, "snap-started-2"))

	// Let the old load finish while the new one is still running.
	if err := os.WriteFile(filepath.Join(state, "snap-go-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, filepath.Join(state, "snap-done-1"))
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 0 && p.snapLoading && p.snapRepoLoaded == ""
	})

	if err := os.WriteFile(filepath.Join(state, "snap-go-2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 1 && p.snapshots[0].ID == "s2" &&
			!p.snapLoading && !p.contentsLoading && p.contentsFor == "s2" &&
			p.snapRepoLoaded == "r1"
	})
}

func TestBackupsInvalidateDuringLoadDropsStaleSnapshots(t *testing.T) {
	svc, state := delayedBackupsServices(t)
	p := NewBackupsPage(svc)
	svc.Host.Update(func() { p.Ensure(svc.Config()) })
	waitForPath(t, filepath.Join(state, "snap-started-1"))

	writeStateFile(t, filepath.Join(state, "snap-out-1"), `[{"id":"s1","time":"2025-01-01T00:00:00Z"}]`)
	writeStateFile(t, filepath.Join(state, "snap-out-2"), `[{"id":"s2","time":"2025-01-02T00:00:00Z"}]`)
	// A finished backup marks the list stale while the old load is running.
	svc.Host.Update(func() {
		p.Invalidate()
		p.Ensure(svc.Config())
	})
	waitForPath(t, filepath.Join(state, "snap-started-2"))

	if err := os.WriteFile(filepath.Join(state, "snap-go-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, filepath.Join(state, "snap-done-1"))
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 0 && p.snapLoading
	})

	if err := os.WriteFile(filepath.Join(state, "snap-go-2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitBackups(t, svc, func() bool {
		return len(p.snapshots) == 1 && p.snapshots[0].ID == "s2" &&
			!p.snapLoading && !p.contentsLoading && p.contentsFor == "s2" &&
			p.snapRepoLoaded == "r1"
	})
}

func TestBackupsEmptyRepoInvalidatesInFlightContents(t *testing.T) {
	svc, state := delayedBackupsServices(t)
	writeStateFile(t, filepath.Join(state, "snap-out-1"), `[{"id":"s1","time":"2025-01-01T00:00:00Z"}]`)
	writeStateFile(t, filepath.Join(state, "snap-out-2"), `[]`)
	writeStateFile(t, filepath.Join(state, "nodes-s1"), "{\"path\":\"/data/a.txt\",\"type\":\"file\"}\n")
	writeStateFile(t, filepath.Join(state, "delay-ls-s1"), "")
	p := NewBackupsPage(svc)
	svc.Host.Update(func() { p.Ensure(svc.Config()) })
	waitForPath(t, filepath.Join(state, "snap-started-1"))
	if err := os.WriteFile(filepath.Join(state, "snap-go-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, filepath.Join(state, "ls-started-s1"))

	svc.Host.Update(p.Refresh)
	waitForPath(t, filepath.Join(state, "snap-started-2"))
	if err := os.WriteFile(filepath.Join(state, "snap-go-2"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitBackups(t, svc, func() bool {
		return p.status.Get() == "No backups yet." && len(p.snapshots) == 0
	})

	// Releasing the old contents load must not repopulate the empty repo.
	if err := os.WriteFile(filepath.Join(state, "ls-go-s1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitForPath(t, filepath.Join(state, "ls-done-s1"))
	waitBackups(t, svc, func() bool {
		return p.contents == nil && !p.contentsLoading && p.contentsFor == "" &&
			p.contentSel.Peek() == "" && len(p.snapshots) == 0 &&
			p.status.Get() == "No backups yet."
	})
}

func TestBackupsSrcSwitchDuringRestoreDoesNotLandStatusOnNewSource(t *testing.T) {
	svc, state := delayedBackupsServices(t)
	p := NewBackupsPage(svc)
	repo := svc.Config().Repositories[0]
	target := filepath.Join(t.TempDir(), "copy")
	svc.Host.Update(func() {
		p.repoID.Set("r1")
		p.restoreTo(repo, "snap1", "s1", target)
	})
	waitForPath(t, filepath.Join(state, "restore-started-snap1"))

	svc.Host.Update(func() {
		p.repoID.Set("r2")
		p.clearRepo()
	})
	svc.Host.Update(func() {
		if p.repoID.Peek() != "r2" {
			t.Errorf("repoID = %q, want r2", p.repoID.Peek())
		}
	})
	if err := os.WriteFile(filepath.Join(state, "restore-go-snap1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	svc.Host.Update(func() {
		if p.status.Get() == "Copy complete." || strings.Contains(p.status.Get(), "Copy complete") {
			t.Errorf("restore completion landed on another source: %q", p.status.Get())
		}
		if p.snapBusy {
			t.Error("source switch left restore busy state stuck")
		}
		if p.repoID.Peek() != "r2" {
			t.Errorf("repoID = %q, want r2", p.repoID.Peek())
		}
	})
}

func TestBackupsFolderPickerMarksBusySynchronously(t *testing.T) {
	svc, _ := delayedBackupsServices(t)
	p := NewBackupsPage(svc)
	p.repoID.Set("r1")
	p.snapshots = []restic.Snapshot{{ID: "s1", ShortID: "s1", Time: time.Now()}}
	p.snapSel.Set("s1")

	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	svc.Host.ChooseFolderFn = func(string, string) (string, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return "", nil
	}
	svc.Host.Update(p.restoreSelected)
	svc.Host.Update(func() {
		if !p.snapBusy {
			t.Fatal("restore was not marked busy synchronously")
		}
	})
	// A second click while the picker is open must be ignored.
	svc.Host.Update(p.restoreSelected)
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Errorf("folder picker opened %d times, want 1", gotCalls)
	}
	close(release)
	waitBackups(t, svc, func() bool { return !p.snapBusy })
	svc.Host.Update(func() {
		if got := p.status.Get(); got != "" {
			t.Errorf("cancelled folder picker status = %q, want empty", got)
		}
	})
}
