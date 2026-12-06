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
}

func (s *Services) Config() config.Config { return s.Store.Snapshot() }
