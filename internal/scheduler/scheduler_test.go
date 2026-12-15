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
	calls    atomic.Int32
	started  chan struct{}
	release  chan struct{}
	result   restic.BackupResult
	err      error
	fn       func(call int32) (restic.BackupResult, error)
	mu       sync.Mutex
	lastRepo restic.Repository
}

func (r *fakeRunner) Backup(ctx context.Context, repo restic.Repository, job restic.BackupJob, progress func(restic.Progress)) (restic.BackupResult, error) {
	call := r.calls.Add(1)
	r.mu.Lock()
	r.lastRepo = repo
	r.mu.Unlock()
	if r.started != nil {
		r.started <- struct{}{}
	}
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return restic.BackupResult{}, ctx.Err()
		}
	} else if ctx.Err() != nil {
		return restic.BackupResult{}, ctx.Err()
	}
	if r.fn != nil {
		return r.fn(call)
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

func TestFallbackWithoutResolverKeepsRESTPassword(t *testing.T) {
	cfg := baseConfig()
	cfg.Repositories[0].RestUsername = "alice"
	cfg.Repositories[0].RestPassword = "restpw"
	store := &fakeStore{cfg: cfg}
	runner := &fakeRunner{}
	notifier := &fakeNotifier{}
	s := New(Options{Store: store, Runner: runner, Notifier: notifier, Resolver: nil})
	if !s.RunNow("job") {
		t.Fatal("manual run did not start")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		title, _, _ := notifier.last()
		if title != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	runner.mu.Lock()
	repo := runner.lastRepo
	runner.mu.Unlock()
	if repo.RESTUsername != "alice" || repo.RESTPassword != "restpw" {
		t.Fatalf("fallback repo = %+v, want RESTUsername/RESTPassword preserved", repo)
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
	cfg.Jobs[0].LastScheduledDate = "2025-01-02"
	runner := &fakeRunner{}
	s, _ := newTestScheduler(cfg, runner, &fakeNotifier{})
	s.tick(time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local))
	time.Sleep(30 * time.Millisecond)
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("job ran despite completed scheduled slot today: %d", n)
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

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func newSchedulerWithStore(store *fakeStore, runner *fakeRunner, notifier *fakeNotifier, now func() time.Time) *Scheduler {
	return New(Options{
		Store: store, Runner: runner, Notifier: notifier,
		Resolver: func(r config.Repository) (restic.Repository, error) {
			return restic.Repository{Location: r.Location, Password: r.Password, LocalPath: r.LocalPath}, nil
		},
		Now: now,
	})
}

func newClockScheduler(cfg config.Config, runner *fakeRunner, notifier *fakeNotifier, clock *fakeClock) (*Scheduler, *fakeStore) {
	store := &fakeStore{cfg: cfg}
	return newSchedulerWithStore(store, runner, notifier, clock.Now), store
}

func waitConfig(t *testing.T, store *fakeStore, cond func(config.Config) bool) config.Config {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		cfg := store.Snapshot()
		if cond(cfg) {
			return cfg
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met; config = %+v", cfg.Jobs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitIdle(t *testing.T, s *Scheduler, jobID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for s.IsRunning(jobID) {
		if time.Now().After(deadline) {
			t.Fatal("job did not become idle")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestManualRunDoesNotSuppressScheduledSlot(t *testing.T) {
	clock := &fakeClock{t: time.Date(2025, 1, 2, 8, 0, 0, 0, time.Local)}
	runner := &fakeRunner{}
	s, store := newClockScheduler(baseConfig(), runner, &fakeNotifier{}, clock)
	if !s.RunNow("job") {
		t.Fatal("manual run did not start")
	}
	cfg := waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastRunUTC != nil && c.Jobs[0].LastSuccessUTC != nil
	})
	waitIdle(t, s, "job")
	if cfg.Jobs[0].LastScheduledDate != "" {
		t.Fatalf("manual run consumed scheduled slot: %q", cfg.Jobs[0].LastScheduledDate)
	}

	clock.Set(time.Date(2025, 1, 2, 8, 31, 0, 0, time.Local))
	s.tick(clock.Now())
	cfg = waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastScheduledDate == "2025-01-02"
	})
	waitIdle(t, s, "job")
	if got := runner.calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want manual + scheduled", got)
	}
	s.Stop()
}

func TestScheduledFailureRetriesOnNextTick(t *testing.T) {
	clock := &fakeClock{t: time.Date(2025, 1, 2, 8, 31, 0, 0, time.Local)}
	runner := &fakeRunner{fn: func(call int32) (restic.BackupResult, error) {
		if call == 1 {
			return restic.BackupResult{}, errTest
		}
		return restic.BackupResult{BytesAdded: 1}, nil
	}}
	s, store := newClockScheduler(baseConfig(), runner, &fakeNotifier{}, clock)
	s.tick(clock.Now())
	cfg := waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastRunUTC != nil
	})
	waitIdle(t, s, "job")
	if cfg.Jobs[0].LastSuccessUTC != nil {
		t.Fatal("failed scheduled run set LastSuccessUtc")
	}
	if cfg.Jobs[0].LastScheduledDate != "" {
		t.Fatalf("failed run consumed slot: %q", cfg.Jobs[0].LastScheduledDate)
	}

	clock.Set(time.Date(2025, 1, 2, 8, 32, 0, 0, time.Local))
	s.tick(clock.Now())
	cfg = waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastSuccessUTC != nil
	})
	waitIdle(t, s, "job")
	if cfg.Jobs[0].LastScheduledDate != "2025-01-02" {
		t.Errorf("LastScheduledDate = %q, want 2025-01-02", cfg.Jobs[0].LastScheduledDate)
	}
	if got := runner.calls.Load(); got != 2 {
		t.Errorf("calls = %d, want retry after failure", got)
	}
	s.Stop()
}

func TestScheduledRunCrossingMidnightKeepsNextDaySlot(t *testing.T) {
	cfg := baseConfig()
	cfg.Jobs[0].ScheduleTime = config.NewDayTime(23, 59)
	clock := &fakeClock{t: time.Date(2025, 1, 2, 23, 59, 0, 0, time.Local)}
	runner := &fakeRunner{started: make(chan struct{}, 2), release: make(chan struct{})}
	s, store := newClockScheduler(cfg, runner, &fakeNotifier{}, clock)
	s.tick(clock.Now())
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled run did not start")
	}

	clock.Set(time.Date(2025, 1, 3, 0, 5, 0, 0, time.Local))
	close(runner.release)
	done := waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastSuccessUTC != nil
	})
	waitIdle(t, s, "job")
	if done.Jobs[0].LastScheduledDate != "2025-01-02" {
		t.Fatalf("LastScheduledDate = %q, want launch slot 2025-01-02", done.Jobs[0].LastScheduledDate)
	}
	if got := done.Jobs[0].LastRunUTC.Time.In(time.Local); got.Day() != 3 || got.Hour() != 0 || got.Minute() != 5 {
		t.Errorf("LastRunUtc = %v, want finish time Jan 3 00:05", got)
	}

	// The next day's slot is still due after the late finish.
	clock.Set(time.Date(2025, 1, 3, 23, 59, 0, 0, time.Local))
	s.tick(clock.Now())
	done = waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastScheduledDate == "2025-01-03"
	})
	waitIdle(t, s, "job")
	if got := runner.calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want next day's run", got)
	}
	s.Stop()
}

func TestCancelledScheduledRunDoesNotConsumeSlot(t *testing.T) {
	cfg := baseConfig()
	clock := &fakeClock{t: time.Date(2025, 1, 2, 8, 31, 0, 0, time.Local)}
	runner := &fakeRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	store := &fakeStore{cfg: cfg}
	s := newSchedulerWithStore(store, runner, &fakeNotifier{}, clock.Now)
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled run did not start")
	}
	cancel()
	s.Stop()

	done := store.Snapshot()
	if done.Jobs[0].LastScheduledDate != "" {
		t.Fatalf("cancelled run consumed slot: %q", done.Jobs[0].LastScheduledDate)
	}
	if done.Jobs[0].LastSuccessUTC != nil {
		t.Fatal("cancelled run marked success")
	}

	// A restarted scheduler on the same day still runs the open slot.
	runner2 := &fakeRunner{}
	s2 := newSchedulerWithStore(store, runner2, &fakeNotifier{}, clock.Now)
	clock.Set(time.Date(2025, 1, 2, 8, 45, 0, 0, time.Local))
	s2.tick(clock.Now())
	done = waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastScheduledDate == "2025-01-02"
	})
	waitIdle(t, s2, "job")
	if runner2.calls.Load() != 1 {
		t.Fatalf("restarted scheduler calls = %d, want 1", runner2.calls.Load())
	}
	s2.Stop()
}

func TestRestartSkipsCompletedSlotSameDay(t *testing.T) {
	cfg := baseConfig()
	clock := &fakeClock{t: time.Date(2025, 1, 2, 8, 31, 0, 0, time.Local)}
	runner := &fakeRunner{}
	s, store := newClockScheduler(cfg, runner, &fakeNotifier{}, clock)
	s.tick(clock.Now())
	waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastScheduledDate == "2025-01-02"
	})
	waitIdle(t, s, "job")
	s.Stop()

	runner2 := &fakeRunner{}
	s2 := newSchedulerWithStore(store, runner2, &fakeNotifier{}, clock.Now)
	clock.Set(time.Date(2025, 1, 2, 12, 0, 0, 0, time.Local))
	s2.tick(clock.Now())
	time.Sleep(50 * time.Millisecond)
	if runner2.calls.Load() != 0 {
		t.Fatalf("restart reran completed slot: %d calls", runner2.calls.Load())
	}

	clock.Set(time.Date(2025, 1, 3, 8, 31, 0, 0, time.Local))
	s2.tick(clock.Now())
	waitConfig(t, store, func(c config.Config) bool {
		return c.Jobs[0].LastScheduledDate == "2025-01-03"
	})
	waitIdle(t, s2, "job")
	s2.Stop()
}

func TestStopRejectsLaunchesWhileStoppingAndAllowsRestart(t *testing.T) {
	cfg := baseConfig()
	cfg.Jobs = append(cfg.Jobs, config.Job{
		ID: "job2", Name: "Other", RepositoryID: "repo",
		Enabled: true, ScheduleTime: config.NewDayTime(9, 0),
	})
	release := make(chan struct{})
	runner := &fakeRunner{started: make(chan struct{}, 1), fn: func(int32) (restic.BackupResult, error) {
		<-release
		return restic.BackupResult{}, nil
	}}
	s, _ := newTestScheduler(cfg, runner, &fakeNotifier{})
	if !s.RunNow("job") {
		t.Fatal("manual run did not start")
	}
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not start")
	}

	stopped := make(chan struct{})
	go func() {
		s.Stop()
		close(stopped)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		stopping := s.state == stateStopping
		s.mu.Unlock()
		if stopping {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduler did not enter stopping state")
		}
		time.Sleep(time.Millisecond)
	}
	if s.RunNow("job2") {
		t.Fatal("RunNow launched while scheduler was stopping")
	}
	if s.Start(context.Background()) {
		t.Fatal("Start succeeded while scheduler was stopping")
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish after cancellation")
	}
	if s.RunNow("job") {
		t.Fatal("RunNow launched after Stop")
	}
	if !s.Start(context.Background()) {
		t.Fatal("cleanly stopped scheduler could not be restarted")
	}
	if s.Start(context.Background()) {
		t.Fatal("second Start succeeded while already running")
	}
	s.Stop()
	s.Stop() // idempotent
}

func TestConcurrentStopRunNowAndTick(t *testing.T) {
	cfg := baseConfig()
	runner := &fakeRunner{fn: func(int32) (restic.BackupResult, error) {
		time.Sleep(time.Millisecond)
		return restic.BackupResult{}, nil
	}}
	s, _ := newTestScheduler(cfg, runner, &fakeNotifier{})
	now := time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.RunNow("job")
				if j%4 == 0 {
					s.tick(now)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(time.Millisecond)
		s.Stop()
	}()
	wg.Wait()
	s.Stop()
	if s.RunNow("job") {
		t.Fatal("RunNow accepted after concurrent Stop")
	}
}

func TestStartedCallbackRunsOffTickerGoroutine(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	runner := &fakeRunner{}
	s, _ := newTestScheduler(baseConfig(), runner, &fakeNotifier{})
	s.events.Started = func(config.Job) {
		close(started)
		<-release
	}
	done := make(chan struct{})
	go func() {
		s.tick(time.Date(2025, 1, 2, 9, 0, 0, 0, time.Local))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tick blocked on Events.Started")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Events.Started did not run")
	}
	close(release)
	waitIdle(t, s, "job")
	s.Stop()
}

type testError string

func (e testError) Error() string { return string(e) }

const errTest = testError("boom")
