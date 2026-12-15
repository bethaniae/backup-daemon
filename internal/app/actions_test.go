package app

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
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

func TestCheckResticMissing(t *testing.T) {
	a := testApp(t)
	a.Restic = restic.New(filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir())
	a.checkRestic()
	state := a.Status.Snapshot()
	if !state.ResticMissing {
		t.Fatalf("expected restic to be reported missing: %+v", state)
	}
	if !strings.Contains(state.Status, "restic not found") {
		t.Errorf("status = %q", state.Status)
	}
}

func TestTrayToolTipFollowsAggregateState(t *testing.T) {
	if got := trayToolTip(lib.RuntimeState{Backing: true, BackingJob: "Daily, Weekly"}); got != "Backing up: Daily, Weekly" {
		t.Errorf("tooltip = %q", got)
	}
	if got := trayToolTip(lib.RuntimeState{}); got != "Backup Manager" {
		t.Errorf("idle tooltip = %q", got)
	}
}

type appTestNotifier struct {
	mu     sync.Mutex
	titles []string
}

func (n *appTestNotifier) Show(title, body string, isError bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.titles = append(n.titles, title)
}

func (n *appTestNotifier) SetEnabled(bool) {}

func (n *appTestNotifier) last() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.titles) == 0 {
		return ""
	}
	return n.titles[len(n.titles)-1]
}

type appBlockingRunner struct {
	mu      sync.Mutex
	started []string
	release chan struct{}
}

func (r *appBlockingRunner) Backup(ctx context.Context, repo restic.Repository, job restic.BackupJob, progress func(restic.Progress)) (restic.BackupResult, error) {
	r.mu.Lock()
	r.started = append(r.started, strings.Join(job.Tags, ","))
	r.mu.Unlock()
	select {
	case <-r.release:
		return restic.BackupResult{}, nil
	case <-ctx.Done():
		return restic.BackupResult{}, ctx.Err()
	}
}

func (r *appBlockingRunner) startedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.started)
}

func TestSyncNowPicksIdleEnabledJob(t *testing.T) {
	a := testApp(t)
	notif := &appTestNotifier{}
	runner := &appBlockingRunner{release: make(chan struct{})}
	_ = a.Store.Update(func(c *config.Config) error {
		c.Repositories = append(c.Repositories, config.Repository{
			ID: "r1", Name: "R", LocalPath: t.TempDir(), Location: "/repo", Password: "pw",
		})
		c.Jobs = append(c.Jobs,
			config.Job{ID: "j1", Name: "One", RepositoryID: "r1", Enabled: true, Tags: []string{"one"}},
			config.Job{ID: "j2", Name: "Two", RepositoryID: "r1", Enabled: true, Tags: []string{"two"}},
		)
		return nil
	})
	a.Notifier = notif
	a.Sched = scheduler.New(scheduler.Options{
		Store: a.Store, Runner: runner, Notifier: notif,
		Resolver: a.Resolver.Resolve,
		Events: scheduler.Events{
			Started: a.onBackupStarted, Progress: a.onBackupProgress,
			Finished: a.onBackupFinished, Idle: a.onBackupIdle,
		},
	})
	if !a.Sched.RunNow("j1") {
		t.Fatal("first job did not start")
	}
	waitFor(t, func() bool { return runner.startedCount() == 1 })

	a.syncNow()
	waitFor(t, func() bool { return runner.startedCount() == 2 })
	if !a.Sched.IsRunning("j1") || !a.Sched.IsRunning("j2") {
		t.Fatalf("both jobs should be running")
	}

	// With every enabled job busy, syncNow reports that clearly.
	a.syncNow()
	if got := notif.last(); got != "Backup already running" {
		t.Errorf("notification = %q, want Backup already running", got)
	}
	close(runner.release)
	waitFor(t, func() bool { return !a.Sched.IsRunning("j1") && !a.Sched.IsRunning("j2") })
	a.Sched.Stop()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNormalizeLocation(t *testing.T) {
	if got := lib.NormalizeLocation("https://restic.example.com/repo/"); got != "rest:https://restic.example.com/repo/" {
		t.Errorf("NormalizeLocation = %q", got)
	}
	if got := lib.NormalizeLocation("rest:https://x/y"); got != "rest:https://x/y" {
		t.Errorf("NormalizeLocation changed a rest: URL: %q", got)
	}
	if !lib.IsValidRepositoryLocation("backups/repo") || !lib.IsValidRepositoryLocation("rest:https://x/y") {
		t.Error("valid locations rejected")
	}
	if lib.IsValidRepositoryLocation("  ") {
		t.Error("empty location accepted")
	}
}

func TestCheckResticTimesOutHungBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "restic")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := resticVersionTimeout
	resticVersionTimeout = 100 * time.Millisecond
	defer func() { resticVersionTimeout = old }()

	a := testApp(t)
	a.Restic = restic.New(script, dir)
	start := time.Now()
	a.checkRestic()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("checkRestic blocked for %v", elapsed)
	}
	state := a.Status.Snapshot()
	if !state.ResticMissing || !strings.Contains(state.Status, "restic not found") {
		t.Fatalf("hung probe result = %+v", state)
	}
}

func TestResticProberUpdatesRuntimeState(t *testing.T) {
	a := testApp(t)
	a.Restic = restic.New(filepath.Join(t.TempDir(), "missing-restic"), t.TempDir())
	a.checkRestic()
	if !a.Status.Snapshot().ResticMissing {
		t.Fatal("missing restic not recorded")
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "restic")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'restic 8.8.8'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.Restic.SetBinary(script)
	a.Services.ProbeRestic()
	waitFor(t, func() bool {
		s := a.Status.Snapshot()
		return !s.ResticMissing && s.ResticVersion == "restic 8.8.8"
	})
	if got := a.Status.Snapshot().Status; got != "Everything is up to date." {
		t.Errorf("status = %q", got)
	}
	a.Stop()
}
