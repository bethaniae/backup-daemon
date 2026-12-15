package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bethaniae/backup-daemon/internal/restic"
)

// ErrSecretNotFound means no secret is stored under a key.
var ErrSecretNotFound = errors.New("secret not found")

// SecretStore keeps small secrets, normally in the OS credential store.
// Implementations may return an error wrapping errors.ErrUnsupported when
// there is no credential store; callers then keep plaintext fallbacks.
type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// Store owns config.json. Reads return deep copies under a read lock, so
// background scheduler work and the UI never race.
type Store struct {
	mu       sync.RWMutex
	cfg      Config
	paths    Paths
	secrets  SecretStore
	log      *slog.Logger
	warnings []string
}

// Open loads the config from dir, migrating legacy plaintext secrets when a
// credential store is available. A corrupt config is preserved and the app
// starts with defaults.
func Open(dir string, secrets SecretStore, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	paths := ForDir(dir)
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	s := &Store{paths: paths, secrets: secrets, log: log, cfg: Default()}

	data, err := os.ReadFile(paths.Config)
	switch {
	case err == nil:
		_ = os.Chmod(paths.Config, 0o600)
		// Load below.
	case errors.Is(err, os.ErrNotExist):
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		return s, nil
	default:
		return nil, fmt.Errorf("read config: %w", err)
	}

	var loaded Config
	corrupted := false
	if err := json.Unmarshal(data, &loaded); err != nil {
		corrupt, writeErr := preserveCorruptCopy(paths.Dir, time.Now(), data)
		if writeErr != nil {
			s.warn("Config could not be read (%v) and could not be preserved: %v", err, writeErr)
		} else {
			s.warn("Config could not be read (%v); a copy is at %s. Starting with defaults.", err, corrupt)
		}
		loaded = Default()
		corrupted = true
	}
	for _, warning := range loaded.loadWarnings {
		s.warn("%s", warning)
	}
	loaded.loadWarnings = nil
	if loaded.Normalize() {
		corrupted = true
	}

	// Preserve the config from before the Go app first touched it. The
	// backup is written once and never overwritten, always with 0600.
	if _, statErr := os.Stat(paths.Backup); errors.Is(statErr, os.ErrNotExist) {
		f, writeErr := os.OpenFile(paths.Backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if writeErr != nil && !errors.Is(writeErr, os.ErrExist) {
			s.warn("Could not preserve the old config at %s: %v", paths.Backup, writeErr)
		} else if writeErr == nil {
			if _, err := f.Write(data); err != nil {
				s.warn("Could not write the old config at %s: %v", paths.Backup, err)
			}
			_ = f.Close()
		}
	} else if statErr == nil {
		if chmodErr := os.Chmod(paths.Backup, 0o600); chmodErr != nil {
			s.warn("Could not restrict permissions on %s: %v", paths.Backup, chmodErr)
		}
	}
	if backupData, readErr := os.ReadFile(paths.Backup); readErr == nil && configContainsSecrets(backupData) {
		s.warn("The old config backup at %s contains the plaintext passwords from the previous app. Delete it from Settings after confirming migration works.", paths.Backup)
	}

	changed := corrupted
	if migrateSecrets(&loaded, secrets, func(format string, args ...any) {
		s.warn(format, args...)
	}) {
		changed = true
	}
	s.cfg = loaded
	if changed {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Snapshot returns a deep copy of the current config.
func (s *Store) Snapshot() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Clone()
}

// Update applies fn to a copy and saves it atomically. The in-memory config
// is replaced only after the write succeeds.
func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg.Clone()
	if err := fn(&next); err != nil {
		return err
	}
	next.Normalize()
	data, err := marshal(next)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.paths.Config, data, 0o600); err != nil {
		return err
	}
	s.cfg = next
	return nil
}

// Save writes the current config.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	data, err := marshal(s.cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.paths.Config, data, 0o600)
}

// Paths returns the app-data locations in use.
func (s *Store) Paths() Paths { return s.paths }

// Warnings returns migration and credential-store warnings for the UI.
func (s *Store) Warnings() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.warnings...)
}

// HasLegacyBackup reports whether config.pre-go.json still exists.
func (s *Store) HasLegacyBackup() bool {
	_, err := os.Stat(s.paths.Backup)
	return err == nil
}

// RemoveLegacyBackup deletes the pre-Go config copy (which may contain
// plaintext passwords) after the user has confirmed migration works.
func (s *Store) RemoveLegacyBackup() error {
	if err := os.Remove(s.paths.Backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", s.paths.Backup, err)
	}
	s.mu.Lock()
	kept := s.warnings[:0]
	for _, w := range s.warnings {
		if strings.Contains(w, s.paths.Backup) {
			continue
		}
		kept = append(kept, w)
	}
	s.warnings = kept
	s.mu.Unlock()
	return nil
}

// configContainsSecrets reports whether a config document (normally the
// pre-Go backup) still carries plaintext passwords or embedded URL
// credentials.
func configContainsSecrets(data []byte) bool {
	var raw struct {
		Repositories []struct {
			Password     string `json:"Password"`
			RestPassword string `json:"RestPassword"`
			Location     string `json:"Location"`
		} `json:"Repositories"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	for _, repo := range raw.Repositories {
		if repo.Password != "" || repo.RestPassword != "" {
			return true
		}
		if restic.HasEmbeddedCredentials(repo.Location) {
			return true
		}
	}
	return false
}

func (s *Store) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.mu.Lock()
	s.warnings = append(s.warnings, msg)
	s.mu.Unlock()
	s.log.Warn(msg)
}

func marshal(c Config) ([]byte, error) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return append(data, '\n'), nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
