package config

import (
	"errors"
	"fmt"
	"strings"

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

// RESTCredentialUpdate is the result of normalizing a restic location and
// reconciling credentials embedded in it with form values.
type RESTCredentialUpdate struct {
	// Location is the rest: URL without any embedded userinfo.
	Location string
	// Username is the effective rest-server username.
	Username string
	// Password is the plaintext fallback to keep in config.json when the
	// credential store could not store a newly supplied password.
	Password string
	// PasswordUpdated reports whether a password was found in the URL or
	// supplied by the caller and should replace any previous stored value.
	PasswordUpdated bool
	// Stored reports whether the updated password was written to the store.
	Stored bool
	// StoreErr is the credential-store failure when Stored is false.
	StoreErr error
	// Changed reports whether the location or credentials changed.
	Changed bool
}

// ApplyRESTCredentials extracts HTTP basic-auth credentials embedded in a
// rest: location, stores the password in the credential store when possible,
// and returns the clean location plus values for the repository config.
//
// Precedence: credentials embedded in the location override form values and
// older stored values; form values replace older stored values when the
// location has no embedded credentials. If the store cannot save the new
// password, it is returned as the plaintext fallback (and any old store entry
// is cleared so it cannot silently win over the new value).
func ApplyRESTCredentials(repoID, location, username, password string, secrets SecretStore) RESTCredentialUpdate {
	update := RESTCredentialUpdate{
		Location: strings.TrimSpace(location),
		Username: strings.TrimSpace(username),
	}
	newPassword := password
	if creds, err := restic.ParseRESTCredentials(update.Location); err == nil {
		update.Location = creds.RepoUrl
		if creds.Username != "" {
			update.Username = creds.Username
		}
		if creds.Password != "" {
			newPassword = creds.Password
		}
		update.Changed = true
	} else if restic.HasEmbeddedCredentials(update.Location) {
		// Never keep a malformed credential-bearing URL in config or pass it
		// to restic/error text. Strip the userinfo so the user can fix it.
		update.Location = restic.RedactLocation(update.Location)
		update.Changed = true
	}
	if newPassword == "" {
		return update
	}
	update.PasswordUpdated = true
	update.Changed = true
	if secrets != nil {
		if err := secrets.Set(RepoRESTPasswordKey(repoID), newPassword); err == nil {
			update.Stored = true
			return update
		} else {
			update.StoreErr = err
			// Do not leave an older secret behind that would take precedence
			// over the new plaintext fallback.
			_ = secrets.Delete(RepoRESTPasswordKey(repoID))
		}
	} else {
		update.StoreErr = errors.New("no credential store")
	}
	update.Password = newPassword
	return update
}

// migrateSecrets moves plaintext secrets into the credential store and strips
// embedded REST credentials from locations. It returns whether the config
// changed. It never fails: when the store is unavailable the plaintext value
// stays in config.json and a warning explains why.
func migrateSecrets(cfg *Config, secrets SecretStore, warn func(string, ...any)) (changed bool) {
	unavailableWarned := false
	warnUnavailable := func(err error) {
		if unavailableWarned {
			return
		}
		warn("No OS credential store is available (%v). Repository passwords stay in config.json; protect that file.", err)
		unavailableWarned = true
	}
	for i := range cfg.Repositories {
		repo := &cfg.Repositories[i]

		if secrets != nil && repo.Password != "" {
			if err := secrets.Set(RepoPasswordKey(repo.ID), repo.Password); err != nil {
				warnUnavailable(err)
			} else {
				repo.Password = ""
				changed = true
			}
		}

		if secrets != nil && repo.RestPassword != "" {
			if err := secrets.Set(RepoRESTPasswordKey(repo.ID), repo.RestPassword); err != nil {
				warnUnavailable(err)
			} else {
				repo.RestPassword = ""
				changed = true
			}
		}

		update := ApplyRESTCredentials(repo.ID, repo.Location, repo.RestUsername, "", secrets)
		if update.Location != repo.Location {
			repo.Location = update.Location
			changed = true
		}
		if update.Username != repo.RestUsername {
			repo.RestUsername = update.Username
			changed = true
		}
		if update.PasswordUpdated {
			if update.Stored {
				if repo.RestPassword != "" {
					repo.RestPassword = ""
					changed = true
				}
			} else {
				if update.StoreErr != nil {
					warnUnavailable(update.StoreErr)
				}
				if repo.RestPassword != update.Password {
					repo.RestPassword = update.Password
					changed = true
				}
			}
		}
	}
	return changed
}

// ResolveRepositoryPassword returns the repository passphrase. A plaintext
// fallback in config.json is authoritative when present: the app only keeps
// it there after failing to write the credential store, so it is newer than
// any stale credential-store entry. Otherwise the credential store is used.
func ResolveRepositoryPassword(repo Repository, secrets SecretStore) (string, error) {
	if repo.Password != "" {
		return repo.Password, nil
	}
	if secrets != nil {
		pw, err := secrets.Get(RepoPasswordKey(repo.ID))
		switch {
		case err == nil && pw != "":
			return pw, nil
		case err != nil && !errors.Is(err, ErrSecretNotFound):
			return "", fmt.Errorf("read repository password from the credential store: %w", err)
		}
	}
	return "", fmt.Errorf("no password stored for source %q", repo.Name)
}

// ResolveRESTPassword returns the rest-server password. Like repository
// passwords, an explicit plaintext fallback or embedded Location credentials
// take precedence over the credential store so a failed update can never
// silently fall back to an older stored secret. A non-not-found
// credential-store error is reported when no other value is available.
func ResolveRESTPassword(repo Repository, secrets SecretStore) (string, error) {
	if repo.RestPassword != "" {
		return repo.RestPassword, nil
	}
	if creds, err := restic.ParseRESTCredentials(repo.Location); err == nil && creds.Password != "" {
		return creds.Password, nil
	}
	if secrets != nil {
		pw, err := secrets.Get(RepoRESTPasswordKey(repo.ID))
		if err == nil && pw != "" {
			return pw, nil
		}
		if err != nil && !errors.Is(err, ErrSecretNotFound) {
			return "", fmt.Errorf("read REST password from the credential store: %w", err)
		}
	}
	return "", nil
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
