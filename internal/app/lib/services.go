package lib

import (
	"log/slog"

	"github.com/bethaniae/backup-daemon/internal/config"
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

	// onConfigChanged tells the shell that config.json changed, so views
	// that read the whole config can be made again from the new snapshot.
	onConfigChanged func()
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
