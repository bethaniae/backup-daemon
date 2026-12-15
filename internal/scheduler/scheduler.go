// Package scheduler runs enabled backup jobs once a day at their configured
// time, plus manual runs triggered from the UI or tray.
package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/crashlog"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

// Store is the config store the scheduler reads and updates.
type Store interface {
	Snapshot() config.Config
	Update(fn func(*config.Config) error) error
}

// Runner performs a backup. *restic.Service implements it.
type Runner interface {
	Backup(ctx context.Context, repo restic.Repository, job restic.BackupJob, progress func(restic.Progress)) (restic.BackupResult, error)
}

// Notifier shows a desktop notification.
type Notifier interface {
	Show(title, body string, isError bool)
}

// Resolver fills in secrets for a repository.
type Resolver func(config.Repository) (restic.Repository, error)

// RunEntry is one completed run.
type RunEntry struct {
	TimestampUTC   time.Time
	JobID          string
	JobName        string
	RepositoryName string
	Success        bool
	Detail         string
	Duration       time.Duration
	BytesAdded     int64
	Manual         bool
}

// Events are called from the scheduler's goroutines.
type Events struct {
	Started  func(job config.Job)
	Progress func(job config.Job, p restic.Progress)
	Finished func(entry RunEntry)
	Idle     func(job config.Job)
}

type lifecycleState int

const (
	stateNew lifecycleState = iota
	stateRunning
	stateStopping
	stateStopped
)

// Scheduler owns the timer and per-job running guards.
type Scheduler struct {
	store   Store
	runner  Runner
	notify  Notifier
	resolve Resolver
	events  Events
	log     *slog.Logger

	interval time.Duration
	now      func() time.Time

	// mu protects the running map, lifecycle state, context and WaitGroup
	// Add/Wait ordering. launch adds to wg while holding mu; Stop changes the
	// state under mu before waiting, so no Add can race a Wait.
	mu      sync.Mutex
	running map[string]bool

	paused atomic.Bool

	state    lifecycleState
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	stopDone chan struct{}
}

// Options configures a Scheduler.
type Options struct {
	Store    Store
	Runner   Runner
	Notifier Notifier
	Resolver Resolver
	Events   Events
	Logger   *slog.Logger
	// Interval is the tick period; 60 seconds when zero.
	Interval time.Duration
	// Now overrides the clock in tests.
	Now func() time.Time
}

// New returns a scheduler.
func New(opts Options) *Scheduler {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 60 * time.Second
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Scheduler{
		store: opts.Store, runner: opts.Runner, notify: opts.Notifier,
		resolve: opts.Resolver, events: opts.Events, log: log,
		interval: interval, now: now, running: map[string]bool{},
		state: stateNew, ctx: ctx, cancel: cancel,
	}
}

// Start begins the timer with an immediate first tick. It reports false when
// the scheduler is already running, stopping, or did not finish a previous
// stop in time. A scheduler stopped cleanly can be started again.
func (s *Scheduler) Start(parent context.Context) bool {
	s.mu.Lock()
	if s.state != stateNew && s.state != stateStopped {
		s.mu.Unlock()
		return false
	}
	oldCancel := s.cancel
	ctx, cancel := context.WithCancel(parent)
	s.ctx = ctx
	s.cancel = cancel
	s.state = stateRunning
	s.wg.Add(1)
	s.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	go func() {
		defer s.wg.Done()
		defer crashlog.Recover()
		s.tick(s.now())
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				s.tick(s.now())
			}
		}
	}()
	return true
}

// Stop interrupts running backups and stops the timer. It is safe to call
// concurrently with Start, RunNow and tick, and is bounded: if work does not
// finish within the timeout the scheduler stays in the stopping state and
// refuses new launches (and Start) until the old work has actually ended.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	switch s.state {
	case stateStopped:
		s.mu.Unlock()
		return
	case stateStopping:
		done := s.stopDone
		s.mu.Unlock()
		s.waitStop(done)
		return
	}
	cancel := s.cancel
	s.cancel = nil
	s.state = stateStopping
	done := make(chan struct{})
	s.stopDone = done
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	go func() {
		defer crashlog.Recover()
		s.wg.Wait()
		s.mu.Lock()
		s.state = stateStopped
		s.stopDone = nil
		close(done)
		s.mu.Unlock()
	}()
	s.waitStop(done)
}

func (s *Scheduler) waitStop(done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		s.log.Warn("scheduler did not stop within 5 seconds")
	}
}

// Paused reports whether scheduled runs are paused. Manual runs still work.
func (s *Scheduler) Paused() bool { return s.paused.Load() }

// SetPaused pauses or resumes scheduled runs.
func (s *Scheduler) SetPaused(paused bool) { s.paused.Store(paused) }

// TogglePause flips the pause state and returns the new value.
func (s *Scheduler) TogglePause() bool {
	next := !s.paused.Load()
	s.paused.Store(next)
	return next
}

// IsRunning reports whether a job is running.
func (s *Scheduler) IsRunning(jobID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[jobID]
}

// RunningJobs returns the names of jobs currently running.
func (s *Scheduler) RunningJobs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.running))
	cfg := s.store.Snapshot()
	for id := range s.running {
		if j := cfg.FindJob(id); j != nil {
			names = append(names, j.Name)
		} else {
			names = append(names, id)
		}
	}
	return names
}

// RunNow starts a manual run. It ignores the schedule and pause, but respects
// the per-job running lock. It reports whether a run started.
func (s *Scheduler) RunNow(jobID string) bool {
	cfg := s.store.Snapshot()
	job := cfg.FindJob(jobID)
	if job == nil {
		return false
	}
	return s.launch(*job, true, "")
}

// tick runs the schedule for the current local time.
func (s *Scheduler) tick(now time.Time) {
	s.mu.Lock()
	ctx := s.ctx
	state := s.state
	s.mu.Unlock()
	if state == stateStopping || state == stateStopped || ctx == nil || ctx.Err() != nil {
		return
	}
	if s.paused.Load() {
		return
	}
	local := now.In(time.Local)
	cfg := s.store.Snapshot()
	slotDate := local.Format("2006-01-02")
	for _, job := range cfg.Jobs {
		if ctx.Err() != nil {
			return
		}
		if !job.Enabled {
			continue
		}
		scheduled := job.ScheduleTime.On(local.Year(), local.Month(), local.Day(), time.Local)
		if local.Before(scheduled) {
			continue
		}
		if ranScheduledSlot(job, slotDate) {
			continue
		}
		s.launch(job, false, slotDate)
	}
}

// ranScheduledSlot reports whether the job's scheduled slot for slotDate
// (local YYYY-MM-DD) already completed successfully. Manual runs and
// unfinished/failed/cancelled scheduled runs do not consume the slot.
func ranScheduledSlot(job config.Job, slotDate string) bool {
	return job.LastScheduledDate != "" && job.LastScheduledDate == slotDate
}

func (s *Scheduler) launch(job config.Job, manual bool, slotDate string) bool {
	s.mu.Lock()
	if s.state == stateStopping || s.state == stateStopped {
		s.mu.Unlock()
		return false
	}
	if s.ctx == nil || s.ctx.Err() != nil {
		s.mu.Unlock()
		return false
	}
	if s.running[job.ID] {
		s.mu.Unlock()
		return false
	}
	s.running[job.ID] = true
	ctx := s.ctx
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer crashlog.Recover()
		// Events.Started runs in the job goroutine, not on the ticker: a
		// slow or main-thread-bound callback must not stall scheduling.
		if ctx.Err() == nil && s.events.Started != nil {
			s.events.Started(job)
		}
		s.run(ctx, job, manual, slotDate)
		s.mu.Lock()
		delete(s.running, job.ID)
		s.mu.Unlock()
		if s.events.Idle != nil {
			s.events.Idle(job)
		}
	}()
	return true
}

func (s *Scheduler) run(ctx context.Context, job config.Job, manual bool, slotDate string) {
	started := s.now()
	cfg := s.store.Snapshot()
	repoCfg := cfg.FindRepository(job.RepositoryID)
	repoName := "the source"
	if repoCfg != nil {
		repoName = repoCfg.Name
	}

	finish := func(success bool, detail string, bytesAdded int64) {
		ended := s.now()
		duration := ended.Sub(started)
		if duration < 0 {
			duration = 0
		}
		finished := ended.UTC()
		finishedTS := config.NewTimestamp(finished)

		updateErr := s.store.Update(func(c *config.Config) error {
			j := c.FindJob(job.ID)
			if j == nil {
				return nil
			}
			j.LastRunUTC = &finishedTS
			if success {
				t := finishedTS
				j.LastSuccessUTC = &t
				// Key the consumed slot by the date it was scheduled for,
				// not by when the run finished, so a run crossing midnight
				// does not skip the next day's slot.
				if !manual && slotDate != "" {
					j.LastScheduledDate = slotDate
				}
			}
			return nil
		})
		if updateErr != nil {
			s.log.Error("save run state", "job", job.Name, "error", updateErr)
		}

		entry := RunEntry{
			TimestampUTC:   finished,
			JobID:          job.ID,
			JobName:        job.Name,
			RepositoryName: repoName,
			Success:        success,
			Detail:         detail,
			Duration:       duration,
			BytesAdded:     bytesAdded,
			Manual:         manual,
		}
		if s.events.Finished != nil {
			s.events.Finished(entry)
		}
		if s.notify != nil && ctx.Err() == nil {
			title, body := syncMessage(job, repoName, success, detail, manual)
			s.notify.Show(title, body, !success)
		}
	}

	if repoCfg == nil {
		finish(false, "Source not found.", 0)
		return
	}
	var repo restic.Repository
	if s.resolve != nil {
		resolved, err := s.resolve(*repoCfg)
		if err != nil {
			finish(false, err.Error(), 0)
			return
		}
		repo = resolved
	} else {
		repo = restic.Repository{
			Location: repoCfg.Location, Password: repoCfg.Password,
			RESTUsername: repoCfg.RestUsername, RESTPassword: repoCfg.RestPassword,
			CACertPath: repoCfg.CACertPath, LocalPath: repoCfg.LocalPath,
		}
	}

	progress := func(p restic.Progress) {
		if p.MessageType == "error" && p.Error != "" && s.notify != nil {
			s.notify.Show("Backup problem", p.Error, true)
		}
		if s.events.Progress != nil {
			s.events.Progress(job, p)
		}
	}
	result, err := s.runner.Backup(ctx, repo, restic.BackupJob{
		LocalPath: repoCfg.LocalPath,
		Excludes:  job.Excludes,
		Tags:      job.Tags,
	}, progress)
	if err != nil {
		detail := err.Error()
		if ctx.Err() != nil {
			detail = "Backup cancelled."
		}
		finish(false, detail, result.BytesAdded)
		return
	}
	if ctx.Err() != nil {
		// Cancelled during shutdown: never treat a late result as a
		// successful scheduled completion for the slot.
		finish(false, "Backup cancelled.", result.BytesAdded)
		return
	}
	finish(true, "Backup completed.", result.BytesAdded)
}

func syncMessage(job config.Job, repoName string, success bool, detail string, manual bool) (string, string) {
	if manual {
		if success {
			return "Manual sync complete", fmt.Sprintf("Your files were backed up successfully to '%s'.", repoName)
		}
		return "Manual sync failed", fmt.Sprintf("The backup to '%s' did not finish: %s", repoName, strings.TrimSpace(detail))
	}
	if success {
		return "Scheduled backup complete", fmt.Sprintf("'%s' was backed up successfully to '%s'.", job.Name, repoName)
	}
	return "Scheduled backup failed", fmt.Sprintf("'%s' could not be backed up: %s", job.Name, strings.TrimSpace(detail))
}
