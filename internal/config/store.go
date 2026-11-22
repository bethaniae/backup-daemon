package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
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
		s.cfg.SchemaVersion = SchemaVersion
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		return s, nil
	default:
		return nil, fmt.Errorf("read config: %w", err)
	}

	var loaded Config
	if err := json.Unmarshal(data, &loaded); err != nil {
		corrupt := corruptName(paths.Dir, time.Now())
		if writeErr := os.WriteFile(corrupt, data, 0o600); writeErr != nil {
			s.warn("Config could not be read (%v) and could not be preserved: %v", err, writeErr)
		} else {
			s.warn("Config could not be read (%v); a copy is at %s. Starting with defaults.", err, corrupt)
		}
		loaded = Default()
	}
	loaded.Normalize()

	legacy := loaded.SchemaVersion < SchemaVersion
	if legacy {
		if _, statErr := os.Stat(paths.Backup); errors.Is(statErr, os.ErrNotExist) {
			if writeErr := os.WriteFile(paths.Backup, data, 0o600); writeErr != nil {
				s.warn("Could not preserve the old config at %s: %v", paths.Backup, writeErr)
			}
		}
		loaded.SchemaVersion = SchemaVersion
	}

	changed := legacy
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
	if next.SchemaVersion == 0 {
		next.SchemaVersion = SchemaVersion
	}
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
	if s.cfg.SchemaVersion == 0 {
		s.cfg.SchemaVersion = SchemaVersion
	}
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
