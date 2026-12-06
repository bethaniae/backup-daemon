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
type AppRuntime struct {
	mu sync.Mutex

	backing        bool
	backingJob     string
	progress       restic.Progress
	progressSet    bool
	recent         []scheduler.RunEntry
	resticMissing  bool
	resticVersion  string
	status         string
	keyringWarning string
}

// RuntimeState is an immutable snapshot of runtime for the views.
type RuntimeState struct {
	Backing        bool
	BackingJob     string
	Percent        float64
	Detail         string
	Indeterminate  bool
	Recent         []scheduler.RunEntry
	ResticMissing  bool
	ResticVersion  string
	Status         string
	KeyringWarning string
}

// Started records that a job began.
func (r *AppRuntime) Started(job config.Job) {
	r.mu.Lock()
	r.backing = true
	r.backingJob = job.Name
	r.progress = restic.Progress{}
	r.progressSet = false
	r.mu.Unlock()
}

// Progress records a status event. It reports whether the snapshot changed.
func (r *AppRuntime) Progress(job config.Job, p restic.Progress) bool {
	if p.MessageType != "status" {
		return false
	}
	r.mu.Lock()
	r.backing = true
	r.backingJob = job.Name
	r.progress = p
	r.progressSet = true
	r.mu.Unlock()
	return true
}

// Finished records a completed run.
func (r *AppRuntime) Finished(entry scheduler.RunEntry) {
	r.mu.Lock()
	r.recent = append(r.recent, entry)
	if len(r.recent) > 200 {
		r.recent = r.recent[len(r.recent)-200:]
	}
	r.backing = false
	r.backingJob = ""
	r.progress = restic.Progress{}
	r.progressSet = false
	if entry.Success {
		r.status = fmt.Sprintf("Last backup: %s (%s)", entry.JobName, entry.TimestampUTC.In(time.Local).Format("Jan 2, 15:04"))
	} else {
		r.status = "Last backup failed: " + entry.Detail
	}
	r.mu.Unlock()
}

// Idle records that no job is running.
func (r *AppRuntime) Idle() {
	r.mu.Lock()
	r.backing = false
	r.backingJob = ""
	r.progress = restic.Progress{}
	r.progressSet = false
	r.mu.Unlock()
}

// ResticChecked records the result of probing the restic binary.
func (r *AppRuntime) ResticChecked(version string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.resticMissing = true
		r.resticVersion = ""
		r.status = "restic not found — set its path in Settings."
		return
	}
	r.resticMissing = false
	r.resticVersion = version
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
	return RuntimeState{
		Backing:        r.backing,
		BackingJob:     r.backingJob,
		Percent:        r.progress.PercentDone * 100,
		Detail:         progressDetail(r.progress),
		Indeterminate:  !r.progressSet || r.progress.TotalBytes <= 0 || r.progress.PercentDone <= 0,
		Recent:         append([]scheduler.RunEntry(nil), r.recent...),
		ResticMissing:  r.resticMissing,
		ResticVersion:  r.resticVersion,
		Status:         r.status,
		KeyringWarning: r.keyringWarning,
	}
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
