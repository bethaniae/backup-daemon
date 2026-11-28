package config

import (
	"errors"
	"fmt"

	"github.com/bethaniae/backup-daemon/internal/restic"
)

// Secret key layout. The credential-store service is "backup-manager".
const (
	secretRepoPassword     = "repo/%s/password"
	secretRepoRESTPassword = "repo/%s/rest-password"
)

// RepoPasswordKey is the credential-store key for a repository passphrase.
func RepoPasswordKey(repoID string) string { return fmt.Sprintf(secretRepoPassword, repoID) }

// RepoRESTPasswordKey is the credential-store key for a rest-server password.
func RepoRESTPasswordKey(repoID string) string { return fmt.Sprintf(secretRepoRESTPassword, repoID) }

// migrateSecrets moves plaintext secrets into the credential store. It
// returns whether the config changed. It never fails: when the store is
// unavailable the plaintext value stays and a warning explains why.
func migrateSecrets(cfg *Config, secrets SecretStore, warn func(string, ...any)) (changed bool) {
	if secrets == nil {
		return false
	}
	unavailableWarned := false
	for i := range cfg.Repositories {
		repo := &cfg.Repositories[i]

		if repo.Password != "" {
			if err := secrets.Set(RepoPasswordKey(repo.ID), repo.Password); err != nil {
				if !unavailableWarned {
					warn("No OS credential store is available (%v). Repository passwords stay in config.json; protect that file.", err)
					unavailableWarned = true
				}
			} else {
				repo.Password = ""
				changed = true
			}
		}

		if repo.RestPassword != "" {
			if err := secrets.Set(RepoRESTPasswordKey(repo.ID), repo.RestPassword); err != nil {
				if !unavailableWarned {
					warn("No OS credential store is available (%v). REST passwords stay in config.json; protect that file.", err)
					unavailableWarned = true
				}
			} else {
				repo.RestPassword = ""
				changed = true
			}
		}

		creds, err := restic.ParseRESTCredentials(repo.Location)
		if err != nil {
			continue
		}
		clean, user, pass := creds.RepoUrl, creds.Username, creds.Password
		if user == "" && pass == "" {
			continue
		}
		if pass != "" {
			if err := secrets.Set(RepoRESTPasswordKey(repo.ID), pass); err != nil {
				if !unavailableWarned {
					warn("No OS credential store is available (%v). REST credentials stay embedded in source locations.", err)
					unavailableWarned = true
				}
				continue // keep the URL intact so restic can still sign in
			}
		}
		// The password (if any) is stored: remove the credentials from the URL.
		repo.Location = clean
		if user != "" && repo.RestUsername == "" {
			repo.RestUsername = user
		}
		changed = true
	}
	return changed
}

// ResolveRepositoryPassword returns the repository passphrase, preferring
// the credential store and falling back to the plaintext field.
func ResolveRepositoryPassword(repo Repository, secrets SecretStore) (string, error) {
	if secrets != nil {
		pw, err := secrets.Get(RepoPasswordKey(repo.ID))
		switch {
		case err == nil && pw != "":
			return pw, nil
		case err != nil && !errors.Is(err, ErrSecretNotFound):
			// A locked keyring is worth surfacing; the plaintext fallback may
			// still let the run proceed.
			if repo.Password != "" {
				return repo.Password, nil
			}
			return "", fmt.Errorf("read repository password from the credential store: %w", err)
		}
	}
	if repo.Password != "" {
		return repo.Password, nil
	}
	return "", fmt.Errorf("no password stored for source %q", repo.Name)
}

// ResolveRESTPassword returns the rest-server password, preferring the
// credential store and falling back to the plaintext field and credentials
// embedded in Location.
func ResolveRESTPassword(repo Repository, secrets SecretStore) string {
	if secrets != nil {
		if pw, err := secrets.Get(RepoRESTPasswordKey(repo.ID)); err == nil && pw != "" {
			return pw
		}
	}
	if repo.RestPassword != "" {
		return repo.RestPassword
	}
	creds, err := restic.ParseRESTCredentials(repo.Location)
	if err != nil {
		return ""
	}
	return creds.Password
}

// ResolveRESTUsername returns the rest-server username from the repository
// or an embedded URL.
func ResolveRESTUsername(repo Repository) string {
	if repo.RestUsername != "" {
		return repo.RestUsername
	}
	creds, err := restic.ParseRESTCredentials(repo.Location)
	if err != nil {
		return ""
	}
	return creds.Username
}
