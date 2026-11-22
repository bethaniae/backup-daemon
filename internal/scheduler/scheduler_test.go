package scheduler

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

type fakeStore struct {
	mu  sync.Mutex
	cfg config.Config
}

func (s *fakeStore) Snapshot() config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Clone()
}

func (s *fakeStore) Update(fn func(*config.Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(&s.cfg)
}

type fakeRunner struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	result  restic.BackupResult
	err     error
}

func (r *fakeRunner) Backup(ctx context.Context, repo restic.Repository, job restic.BackupJob, progress func(restic.Progress)) (restic.BackupResult, error) {
	r.calls.Add(1)
	if r.started != nil {
		r.started <- struct{}{}
	}
	if r.release != nil {
		<-r.release
	}
	return r.result, r.err
}

type fakeNotifier struct {
	mu     sync.Mutex
	titles []string
	bodies []string
	errors []bool
}

func (n *fakeNotifier) Show(title, body string, isError bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.titles = append(n.titles, title)
	n.bodies = append(n.bodies, body)
	n.errors = append(n.errors, isError)
}

func (n *fakeNotifier) last() (string, string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.titles) == 0 {
		return "", "", false
	}
	i := len(n.titles) - 1
	return n.titles[i], n.bodies[i], n.errors[i]
}

func baseConfig() config.Config {
	return config.Config{
		Repositories: []config.Repository{{ID: "repo", Name: "Remote", LocalPath: "/data", Location: "/repo", Password: "pw"}},
		Jobs: []config.Job{{
			ID: "job", Name: "Daily", RepositoryID: "repo",
			Enabled: true, ScheduleTime: config.NewDayTime(8, 30),
		}},
	}
}

func newTestScheduler(cfg config.Config, runner *fakeRunner, notifier *fakeNotifier) (*Scheduler, *fakeStore) {
	store := &fakeStore{cfg: cfg}
	s := New(Options{
		Store: store, Runner: runner, Notifier: notifier,
		Resolver: func(r config.Repository) (restic.Repository, error) {
			return restic.Repository{Location: r.Location, Password: r.Password, LocalPath: r.LocalPath}, nil
		},
		Logger: nil,
		Now:    func() time.Time { return time.Now() },
	})
	return s, store
}

func TestTickRunsWhenDue(t *testing.T) {
	runner := &fakeRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	notifier := &fakeNotifier{}
	s, store := newTestScheduler(baseConfig(), runner, notifier)

	now := time.Date(2025, 1, 2, 8, 31, 0, 0, time.Local)
	s.tick(now)
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("backup did not start")
	}
	close(runner.release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		cfg := store.Snapshot()
		if cfg.Jobs[0].LastRunUTC != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run state was not saved")
		}
		time.Sleep(5 * time.Millisecond)
	}
	title, _, isErr := notifier.last()
	if title != "Scheduled backup complete" || isErr {
		t.Fatalf("notification = %q, error=%v", title, isErr)
	}
	s.Stop()
}

func TestTickSkipsBeforeTime(t *testing.T) {
	runner := &fakeRunner{}
	s, _ := newTestScheduler(baseConfig(), runner, &fakeNotifier{})
	s.tick(time.Date(2025, 1, 2, 8, 29, 0, 0, time.Local))
	time.Sleep(30 * time.Millisecond)
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("runner called %d times before the schedule", n)
	}
}

func TestTickSkipsAlreadyRanToday(t *testing.T) {
	cfg := baseConfig()
	last := config.NewTimestamp(time.Date(2025, 1, 2, 7, 0, 0, 0, time.Local).UTC())
	cfg.Jobs[0].LastRunUTC = &last
	runner := &fakeRunner{}
	s, _ := newTestScheduler(cfg, runner, &fakeNotifier{})
	s.tick(time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local))
	time.Sleep(30 * time.Millisecond)
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("job ran despite LastRunUtc today: %d", n)
	}
}

func TestTickSkipsDisabledAndPaused(t *testing.T) {
	cfg := baseConfig()
	cfg.Jobs[0].Enabled = false
	runner := &fakeRunner{}
	s, _ := newTestScheduler(cfg, runner, &fakeNotifier{})
	s.tick(time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local))
	time.Sleep(30 * time.Millisecond)
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("disabled job ran: %d", n)
	}

	cfg = baseConfig()
	runner = &fakeRunner{}
	s, _ = newTestScheduler(cfg, runner, &fakeNotifier{})
	s.SetPaused(true)
	s.tick(time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local))
	time.Sleep(30 * time.Millisecond)
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("paused scheduler ran: %d", n)
	}
}

func TestDuplicateRunsAreSkipped(t *testing.T) {
	runner := &fakeRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	s, _ := newTestScheduler(baseConfig(), runner, &fakeNotifier{})
	now := time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local)
	s.tick(now)
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first run did not start")
	}
	s.tick(now)
	time.Sleep(50 * time.Millisecond)
	if n := runner.calls.Load(); n != 1 {
		t.Fatalf("runner called %d times, want 1", n)
	}
	if s.RunNow("job") {
		t.Fatal("manual run started while the job was already running")
	}
	close(runner.release)
	s.Stop()
}

func TestRunNowIgnoresPause(t *testing.T) {
	runner := &fakeRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	notifier := &fakeNotifier{}
	s, _ := newTestScheduler(baseConfig(), runner, notifier)
	s.SetPaused(true)
	if !s.RunNow("job") {
		t.Fatal("manual run did not start")
	}
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("manual run did not reach the runner")
	}
	close(runner.release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		title, _, _ := notifier.last()
		if title != "" {
			if title != "Manual sync complete" {
				t.Fatalf("title = %q", title)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no notification")
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Stop()
}

func TestFailureUpdatesLastRunButNotLastSuccess(t *testing.T) {
	runner := &fakeRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	notifier := &fakeNotifier{}
	s, store := newTestScheduler(baseConfig(), runner, notifier)
	s.tick(time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local))
	<-runner.started
	runner.err = errTest
	close(runner.release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		cfg := store.Snapshot()
		if cfg.Jobs[0].LastRunUTC != nil {
			if cfg.Jobs[0].LastSuccessUTC != nil {
				t.Fatal("LastSuccessUtc set for a failed run")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run state not saved")
		}
		time.Sleep(5 * time.Millisecond)
	}
	title, _, isErr := notifier.last()
	if title != "Scheduled backup failed" || !isErr {
		t.Fatalf("notification = %q error=%v", title, isErr)
	}
	s.Stop()
}

type testError string

func (e testError) Error() string { return string(e) }

const errTest = testError("boom")
