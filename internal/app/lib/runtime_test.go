package lib

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

func TestRuntimeTracksOverlappingJobsIndependently(t *testing.T) {
	r := &AppRuntime{}
	jobA := config.Job{ID: "a", Name: "Alpha"}
	jobB := config.Job{ID: "b", Name: "Beta"}

	r.Started(jobA)
	r.Progress(jobA, restic.Progress{
		MessageType: "status", PercentDone: 0.4, TotalBytes: 100, BytesDone: 40,
		TotalFiles: 10, FilesDone: 4, CurrentFile: "/data/file-a",
	})
	r.Started(jobB)
	state := r.Snapshot()
	if !state.Backing || state.BackingJob != "Alpha, Beta" {
		t.Fatalf("state = %+v, want both jobs active", state)
	}
	if len(state.RunningJobs) != 2 || len(state.BackingJobs) != 2 {
		t.Fatalf("running jobs = %+v / %v", state.RunningJobs, state.BackingJobs)
	}
	if state.Percent != 40 || !strings.Contains(state.Detail, "file-a") {
		t.Errorf("primary progress = %v / %q, want Alpha's", state.Percent, state.Detail)
	}

	r.Progress(jobB, restic.Progress{
		MessageType: "status", PercentDone: 0.2, TotalBytes: 100, BytesDone: 20,
		CurrentFile: "/data/file-b",
	})
	state = r.Snapshot()
	if state.Percent != 40 || !strings.Contains(state.Detail, "file-a") {
		t.Errorf("progress flickered between jobs: %v / %q", state.Percent, state.Detail)
	}
	if got := state.RunningJobs[1]; got.JobID != "b" || got.Percent != 20 || !strings.Contains(got.Detail, "file-b") {
		t.Errorf("per-job Beta progress = %+v", got)
	}

	r.Finished(scheduler.RunEntry{
		TimestampUTC: time.Now(), JobID: "a", JobName: "Alpha",
		RepositoryName: "Repo", Success: true, Detail: "Backup completed.",
	})
	state = r.Snapshot()
	if !state.Backing || state.BackingJob != "Beta" {
		t.Fatalf("after Alpha finished, state = %+v, want Beta still backing up", state)
	}
	if state.Percent != 20 || !strings.Contains(state.Detail, "file-b") {
		t.Errorf("after Alpha finished, progress = %v / %q, want Beta's", state.Percent, state.Detail)
	}
	if len(state.RunningJobs) != 1 || state.RunningJobs[0].JobID != "b" {
		t.Errorf("running jobs after Alpha finished = %+v", state.RunningJobs)
	}

	// The scheduler emits Idle after Finished; it must not clear Beta.
	r.Idle(jobA)
	if state = r.Snapshot(); !state.Backing || state.BackingJob != "Beta" {
		t.Fatalf("Idle(Alpha) cleared Beta: %+v", state)
	}

	r.Finished(scheduler.RunEntry{
		TimestampUTC: time.Now(), JobID: "b", JobName: "Beta",
		RepositoryName: "Repo", Success: false, Detail: "failed",
	})
	state = r.Snapshot()
	if state.Backing || state.BackingJob != "" || len(state.RunningJobs) != 0 {
		t.Errorf("after both finished, state = %+v", state)
	}
	if len(state.Recent) != 2 {
		t.Errorf("recent = %d, want 2", len(state.Recent))
	}
	if !strings.Contains(state.Status, "failed") {
		t.Errorf("status = %q, want failure status", state.Status)
	}
}

func TestRuntimeHandlesConcurrentStartProgressFinish(t *testing.T) {
	r := &AppRuntime{}
	const count = 8
	jobs := make([]config.Job, count)
	for i := range jobs {
		jobs[i] = config.Job{ID: string(rune('a' + i)), Name: string(rune('A' + i))}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func(job config.Job) {
			defer wg.Done()
			<-start
			r.Started(job)
			for n := 0; n < 10; n++ {
				r.Progress(job, restic.Progress{
					MessageType: "status", PercentDone: float64(n+1) / 10,
					TotalBytes: 100, BytesDone: int64(n + 1), CurrentFile: "/data/" + job.ID,
				})
			}
		}(job)
	}
	close(start)
	wg.Wait()
	state := r.Snapshot()
	if !state.Backing || len(state.RunningJobs) != count {
		t.Fatalf("state after concurrent progress = %+v", state)
	}

	finish := make(chan struct{})
	for i, job := range jobs {
		wg.Add(1)
		go func(i int, job config.Job) {
			defer wg.Done()
			<-finish
			r.Finished(scheduler.RunEntry{
				TimestampUTC: time.Now(), JobID: job.ID, JobName: job.Name,
				RepositoryName: "Repo", Success: i%2 == 0,
			})
			if i%2 == 0 {
				r.Idle(job)
			}
		}(i, job)
	}
	close(finish)
	wg.Wait()
	state = r.Snapshot()
	if state.Backing || len(state.RunningJobs) != 0 || len(state.Recent) != count {
		t.Fatalf("state after concurrent finishes = %+v", state)
	}
}

func TestRuntimePersistsRecentRunsAndRemovesDeletedJob(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Open(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &AppRuntime{}
	r.AttachHistory(store)
	ts := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	r.Finished(scheduler.RunEntry{
		TimestampUTC: ts, JobID: "j1", JobName: "One", RepositoryName: "Repo",
		Success: true, Detail: "Backup completed.", Duration: 2 * time.Second, BytesAdded: 42, Manual: true,
	})
	r.Finished(scheduler.RunEntry{
		TimestampUTC: ts.Add(time.Minute), JobID: "j2", JobName: "Two", RepositoryName: "Repo",
		Success: false, Detail: "failed",
	})

	reopened, err := config.Open(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r2 := &AppRuntime{}
	r2.AttachHistory(reopened)
	recent := r2.Snapshot().Recent
	if len(recent) != 2 {
		t.Fatalf("recent after reopen = %d, want 2: %+v", len(recent), recent)
	}
	if recent[0].JobID != "j1" || recent[0].BytesAdded != 42 || !recent[0].Manual || recent[0].Duration != 2*time.Second {
		t.Errorf("persisted entry lost fields: %+v", recent[0])
	}

	r2.RemoveJob("j1")
	recent = r2.Snapshot().Recent
	if len(recent) != 1 || recent[0].JobID != "j2" {
		t.Fatalf("after RemoveJob(j1) = %+v", recent)
	}
	again, err := config.Open(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r3 := &AppRuntime{}
	r3.AttachHistory(again)
	if got := r3.Snapshot().Recent; len(got) != 1 || got[0].JobID != "j2" {
		t.Fatalf("job removal did not persist: %+v", got)
	}
}

func TestRuntimeLateResticProbeDoesNotOverwriteBackupStatus(t *testing.T) {
	r := &AppRuntime{}
	oldProbe := r.BeginResticProbe()
	r.Finished(scheduler.RunEntry{
		TimestampUTC: time.Now(), JobID: "j1", JobName: "Daily",
		RepositoryName: "Repo", Success: true, Detail: "Backup completed.",
	})
	r.ResticChecked(oldProbe, "restic 0.18.1", nil)
	state := r.Snapshot()
	if !strings.Contains(state.Status, "Last backup:") {
		t.Fatalf("late probe overwrote backup status: %q", state.Status)
	}
	if state.ResticVersion != "restic 0.18.1" || state.ResticMissing {
		t.Errorf("restic fields not updated: %+v", state)
	}

	freshProbe := r.BeginResticProbe()
	r.ResticChecked(freshProbe, "restic 0.18.1", nil)
	if state = r.Snapshot(); state.Status != "Everything is up to date." {
		t.Errorf("fresh probe status = %q", state.Status)
	}

	// A probe superseded by another probe is ignored completely.
	stale := r.BeginResticProbe()
	latest := r.BeginResticProbe()
	r.ResticChecked(stale, "old version", nil)
	if state = r.Snapshot(); state.ResticVersion != "restic 0.18.1" {
		t.Errorf("stale probe changed restic version: %+v", state)
	}
	r.ResticChecked(latest, "", errMissingRestic)
	state = r.Snapshot()
	if !state.ResticMissing || state.ResticVersion != "" {
		t.Errorf("latest failure not recorded: %+v", state)
	}
	if state.Status != "restic not found — set its path in Settings." {
		t.Errorf("failure status = %q", state.Status)
	}
}

var errMissingRestic = &probeError{"missing"}

type probeError struct{ s string }

func (e *probeError) Error() string { return e.s }
