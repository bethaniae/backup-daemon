package lib

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/crashlog"
	"github.com/bethaniae/backup-daemon/internal/restic"
	"github.com/bethaniae/backup-daemon/internal/scheduler"
)

// notifier is the notification surface the app and scheduler need.
type notifier interface {
	Show(title, body string, isError bool)
	SetEnabled(enabled bool)
}

// secretStore is the credential store surface the app needs.
type secretStore interface {
	config.SecretStore
	Available() (ok bool, known bool, err error)
}

type Services struct {
	Store    *config.Store
	Restic   *restic.Service
	Sched    *scheduler.Scheduler
	Notifier notifier
	Secrets  secretStore
	Log      *slog.Logger
	Paths    config.Paths
	Resolver repositoryResolver
	Host     *UiHost
	Status   *AppRuntime

	// Ctx is the application's root context. It is cancelled on quit so
	// page operations and their restic subprocesses stop.
	Ctx context.Context

	workMu   sync.Mutex
	workWG   sync.WaitGroup
	stopping bool

	// onConfigChanged tells the shell that config.json changed, so views
	// that read the whole config can be made again from the new snapshot.
	onConfigChanged func()

	// resticProber lets Settings ask the shell to probe the restic binary
	// again and update the shared runtime state.
	resticProber func()
}

func (s *Services) Config() config.Config { return s.Store.Snapshot() }

// SetConfigChanged registers the shell's hook for config.json changes.
func (s *Services) SetConfigChanged(fn func()) { s.onConfigChanged = fn }

// ConfigChanged calls the shell's hook, if any. Pages call it after they
// save config.json. It is safe on a nil Services and on a headless one.
func (s *Services) ConfigChanged() {
	if s != nil && s.onConfigChanged != nil {
		s.onConfigChanged()
	}
}

// SetResticProber registers the shell's hook for re-probing restic.
func (s *Services) SetResticProber(fn func()) { s.resticProber = fn }

// ProbeRestic asks the shell to probe the restic binary again, if a shell is
// attached.
func (s *Services) ProbeRestic() {
	if s != nil && s.resticProber != nil {
		s.resticProber()
	}
}

// Context returns the application's root context, or a background context
// when a headless test did not set one.
func (s *Services) Context() context.Context {
	if s != nil && s.Ctx != nil {
		return s.Ctx
	}
	return context.Background()
}

// Go starts a tracked background task. It refuses new work once shutdown has
// begun, so WaitGroup.Add always happens before Wait.
func (s *Services) Go(fn func()) bool {
	if s == nil {
		go fn()
		return true
	}
	s.workMu.Lock()
	if s.stopping {
		s.workMu.Unlock()
		return false
	}
	s.workWG.Add(1)
	s.workMu.Unlock()
	go func() {
		defer s.workWG.Done()
		crashlog.Guard(fn)
	}()
	return true
}

// StopWork refuses new tasks and waits up to timeout for running ones.
func (s *Services) StopWork(timeout time.Duration) {
	if s == nil {
		return
	}
	s.workMu.Lock()
	s.stopping = true
	s.workMu.Unlock()

	done := make(chan struct{})
	go func() {
		defer crashlog.Recover()
		s.workWG.Wait()
		close(done)
	}()
	if timeout <= 0 {
		<-done
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
