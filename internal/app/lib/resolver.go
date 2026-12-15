package lib

import (
	"errors"
	"fmt"

	"github.com/bethaniae/backup-daemon/internal/config"
	"github.com/bethaniae/backup-daemon/internal/pathutil"
	"github.com/bethaniae/backup-daemon/internal/restic"
)

var errMissingPassword = errors.New("enter the repository password")

// repositoryResolver turns configured repositories into restic repositories
// with credentials filled in.
type repositoryResolver struct {
	store   *config.Store
	secrets secretStore
}

func NewRepositoryResolver(store *config.Store, secrets secretStore) repositoryResolver {
	return repositoryResolver{
		store:   store,
		secrets: secrets,
	}
}

// Resolve fills in credentials for a saved repository.
func (r repositoryResolver) Resolve(repo config.Repository) (restic.Repository, error) {
	cfg := r.store.Snapshot()
	password, err := config.ResolveRepositoryPassword(repo, r.secrets)
	if err != nil {
		return restic.Repository{}, err
	}
	restPassword, err := config.ResolveRESTPassword(repo, r.secrets)
	if err != nil {
		return restic.Repository{}, err
	}
	localPath, err := pathutil.Absolute(repo.LocalPath)
	if err != nil {
		return restic.Repository{}, fmt.Errorf("local copy folder: %w", err)
	}
	caPath, err := pathutil.Absolute(firstNonEmpty(repo.CACertPath, cfg.Settings.CACertPath))
	if err != nil {
		return restic.Repository{}, fmt.Errorf("CA certificate: %w", err)
	}
	return restic.Repository{
		Location:     repo.Location,
		Password:     password,
		RESTUsername: firstNonEmpty(repo.RestUsername, cfg.Settings.RestUsername),
		RESTPassword: restPassword,
		CACertPath:   caPath,
		LocalPath:    localPath,
	}, nil
}

// ResolveDraft resolves secrets for a possibly unsaved editor. Passwords typed
// into the form take precedence over the stored ones.
func (r repositoryResolver) ResolveDraft(repo config.Repository) (restic.Repository, error) {
	cfg := r.store.Snapshot()
	password := repo.Password
	if password == "" && repo.ID != "" {
		var err error
		password, err = config.ResolveRepositoryPassword(repo, r.secrets)
		if err != nil {
			return restic.Repository{}, err
		}
	}
	if password == "" {
		return restic.Repository{}, errMissingPassword
	}
	restPassword := repo.RestPassword
	if restPassword == "" && repo.ID != "" {
		var err error
		restPassword, err = config.ResolveRESTPassword(repo, r.secrets)
		if err != nil {
			return restic.Repository{}, err
		}
	}
	localPath, err := pathutil.Absolute(repo.LocalPath)
	if err != nil {
		return restic.Repository{}, fmt.Errorf("local copy folder: %w", err)
	}
	caPath, err := pathutil.Absolute(firstNonEmpty(repo.CACertPath, cfg.Settings.CACertPath))
	if err != nil {
		return restic.Repository{}, fmt.Errorf("CA certificate: %w", err)
	}
	return restic.Repository{
		Location:     repo.Location,
		Password:     password,
		RESTUsername: firstNonEmpty(repo.RestUsername, cfg.Settings.RestUsername),
		RESTPassword: restPassword,
		CACertPath:   caPath,
		LocalPath:    localPath,
	}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
