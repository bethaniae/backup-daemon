package lib

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

// runtime holds the state written by scheduler goroutines and read by views.
// It is the only app state that needs a mutex: everything else is touched on
// MyGo's main thread, and config.Store guards its own snapshot.
type jobRun struct {
	jobName     string
	progress    restic.Progress
	progressSet bool
}

type AppRuntime struct {
	mu sync.Mutex

	running        map[string]*jobRun
	runningOrder   []string
	recent         []scheduler.RunEntry
	history        *config.Store
	resticMissing  bool
	resticVersion  string
	status         string
	keyringWarning string

	statusSeq uint64
	probeSeq  uint64
}

// RunningJob is one job currently backing up.
type RunningJob struct {
	JobID         string
	JobName       string
	Percent       float64
	Detail        string
	Indeterminate bool
}

// RuntimeState is an immutable snapshot of runtime for the views.
type RuntimeState struct {
	Backing        bool
	BackingJob     string
	BackingJobs    []string
	RunningJobs    []RunningJob
	Percent        float64
	Detail         string
	Indeterminate  bool
	Recent         []scheduler.RunEntry
	ResticMissing  bool
	ResticVersion  string
	Status         string
	KeyringWarning string
}

// AttachHistory restores recent activity from store and persists future
// entries there so the dashboard history survives restarts.
func (r *AppRuntime) AttachHistory(store *config.Store) {
	if store == nil {
		return
	}
	records := store.Snapshot().RecentRuns
	loaded := make([]scheduler.RunEntry, 0, len(records))
	for _, rec := range records {
		loaded = append(loaded, scheduler.RunEntry{
			TimestampUTC:   rec.TimestampUTC.Time,
			JobID:          rec.JobID,
			JobName:        rec.JobName,
			RepositoryName: rec.RepositoryName,
			Success:        rec.Success,
			Detail:         rec.Detail,
			Duration:       time.Duration(rec.DurationNS),
			BytesAdded:     rec.BytesAdded,
			Manual:         rec.Manual,
		})
	}
	r.mu.Lock()
	r.history = store
	r.recent = append(loaded, r.recent...)
	if len(r.recent) > 200 {
		r.recent = r.recent[len(r.recent)-200:]
	}
	r.mu.Unlock()
}

func (r *AppRuntime) persistRecentLocked() (*config.Store, []scheduler.RunEntry) {
	if r.history == nil {
		return nil, nil
	}
	entries := append([]scheduler.RunEntry(nil), r.recent...)
	return r.history, entries
}

func persistRecent(store *config.Store, entries []scheduler.RunEntry) {
	if store == nil {
		return
	}
	records := make([]config.RunRecord, len(entries))
	for i, entry := range entries {
		records[i] = config.RunRecord{
			TimestampUTC:   config.NewTimestamp(entry.TimestampUTC),
			JobID:          entry.JobID,
			JobName:        entry.JobName,
			RepositoryName: entry.RepositoryName,
			Success:        entry.Success,
			Detail:         entry.Detail,
			DurationNS:     int64(entry.Duration),
			BytesAdded:     entry.BytesAdded,
			Manual:         entry.Manual,
		}
	}
	_ = store.Update(func(c *config.Config) error {
		c.RecentRuns = records
		return nil
	})
}

// RemoveJob drops history entries belonging to a deleted job and persists the
// change, matching the Jobs page's delete confirmation.
func (r *AppRuntime) RemoveJob(jobID string) {
	r.mu.Lock()
	kept := make([]scheduler.RunEntry, 0, len(r.recent))
	for _, entry := range r.recent {
		if entry.JobID != jobID {
			kept = append(kept, entry)
		}
	}
	r.recent = kept
	store, entries := r.persistRecentLocked()
	r.mu.Unlock()
	persistRecent(store, entries)
}

// ResticProbe identifies one restic version probe. A probe result only
// updates the runtime status if no newer probe started and no newer status
// event (such as a finished backup) occurred since the probe began.
type ResticProbe struct {
	probe  uint64
	status uint64
}

// BeginResticProbe registers a probe and returns its token.
func (r *AppRuntime) BeginResticProbe() ResticProbe {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.probeSeq++
	return ResticProbe{probe: r.probeSeq, status: r.statusSeq}
}

// Started records that a job began.
func (r *AppRuntime) Started(job config.Job) {
	r.mu.Lock()
	if r.running == nil {
		r.running = map[string]*jobRun{}
	}
	if _, ok := r.running[job.ID]; !ok {
		r.runningOrder = append(r.runningOrder, job.ID)
	}
	r.running[job.ID] = &jobRun{jobName: job.Name}
	r.mu.Unlock()
}

// Progress records a status event. It reports whether the snapshot changed.
func (r *AppRuntime) Progress(job config.Job, p restic.Progress) bool {
	if p.MessageType != "status" {
		return false
	}
	r.mu.Lock()
	if r.running == nil {
		r.running = map[string]*jobRun{}
	}
	run, ok := r.running[job.ID]
	if !ok {
		run = &jobRun{jobName: job.Name}
		r.running[job.ID] = run
		r.runningOrder = append(r.runningOrder, job.ID)
	}
	if job.Name != "" {
		run.jobName = job.Name
	}
	run.progress = p
	run.progressSet = true
	r.mu.Unlock()
	return true
}

// Finished records a completed run and removes that job from the active set.
func (r *AppRuntime) Finished(entry scheduler.RunEntry) {
	r.mu.Lock()
	r.recent = append(r.recent, entry)
	if len(r.recent) > 200 {
		r.recent = r.recent[len(r.recent)-200:]
	}
	r.removeRunningLocked(entry.JobID)
	r.statusSeq++
	if entry.Success {
		r.status = fmt.Sprintf("Last backup: %s (%s)", entry.JobName, entry.TimestampUTC.In(time.Local).Format("Jan 2, 15:04"))
	} else {
		r.status = "Last backup failed: " + entry.Detail
	}
	store, entries := r.persistRecentLocked()
	r.mu.Unlock()
	persistRecent(store, entries)
}

// Idle records that a job is no longer running, leaving other jobs active.
func (r *AppRuntime) Idle(job config.Job) {
	r.mu.Lock()
	r.removeRunningLocked(job.ID)
	r.mu.Unlock()
}

func (r *AppRuntime) removeRunningLocked(jobID string) {
	if r.running == nil {
		return
	}
	if _, ok := r.running[jobID]; !ok {
		return
	}
	delete(r.running, jobID)
	kept := r.runningOrder[:0]
	for _, id := range r.runningOrder {
		if id != jobID {
			kept = append(kept, id)
		}
	}
	r.runningOrder = kept
}

// ResticChecked records the result of probing the restic binary. A stale
// probe (one superseded by a newer probe) is ignored; a probe that began
// before a newer backup status still updates the restic fields but leaves
// the newer status alone.
func (r *AppRuntime) ResticChecked(probe ResticProbe, version string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if probe.probe != 0 && probe.probe != r.probeSeq {
		return
	}
	if err != nil {
		r.resticMissing = true
		r.resticVersion = ""
	} else {
		r.resticMissing = false
		r.resticVersion = version
	}
	if probe.probe != 0 && probe.status < r.statusSeq {
		return
	}
	r.statusSeq++
	if err != nil {
		r.status = "restic not found — set its path in Settings."
		return
	}
	r.status = "Everything is up to date."
}

// SetKeyringWarning records a credential-store warning for the dashboard.
func (r *AppRuntime) SetKeyringWarning(msg string) {
	r.mu.Lock()
	r.keyringWarning = msg
	r.mu.Unlock()
}

// Snapshot returns a copy of the runtime state.
func (r *AppRuntime) Snapshot() RuntimeState {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := RuntimeState{
		Backing:        len(r.running) > 0,
		Indeterminate:  true,
		Recent:         append([]scheduler.RunEntry(nil), r.recent...),
		ResticMissing:  r.resticMissing,
		ResticVersion:  r.resticVersion,
		Status:         r.status,
		KeyringWarning: r.keyringWarning,
	}
	for _, id := range r.runningOrder {
		run, ok := r.running[id]
		if !ok {
			continue
		}
		percent := run.progress.PercentDone * 100
		detail := progressDetail(run.progress)
		indeterminate := !run.progressSet || run.progress.TotalBytes <= 0 || run.progress.PercentDone <= 0
		state.BackingJobs = append(state.BackingJobs, run.jobName)
		state.RunningJobs = append(state.RunningJobs, RunningJob{
			JobID:         id,
			JobName:       run.jobName,
			Percent:       percent,
			Detail:        detail,
			Indeterminate: indeterminate,
		})
		if len(state.RunningJobs) == 1 {
			state.Percent = percent
			state.Detail = detail
			state.Indeterminate = indeterminate
		}
	}
	if len(state.BackingJobs) > 0 {
		state.BackingJob = strings.Join(state.BackingJobs, ", ")
	}
	return state
}

func progressDetail(p restic.Progress) string {
	var parts []string
	if p.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("%s / %s files", HumanCount(p.FilesDone), HumanCount(p.TotalFiles)))
	}
	if p.CurrentFile != "" {
		parts = append(parts, filepath.Base(p.CurrentFile))
	}
	if len(parts) == 0 {
		return "Preparing backup…"
	}
	return strings.Join(parts, " — ")
}
