// Package secrets stores repository passphrases in the OS credential store,
// with a clear indication when no store exists so the app can fall back to
// config.json.
package secrets

import (
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo"

	"github.com/bethaniae/backup-daemon/internal/config"
)

// Service groups this app's secrets in the system credential store.
const Service = "backup-manager"

// Store implements config.SecretStore with mygo.Secrets.
type Store struct {
	mod mygo.SecretsModule

	mu        sync.Mutex
	available int8 // 0 unknown, 1 yes, -1 no
	lastErr   error
}

// New returns a store backed by the system credential store.
func New() *Store {
	return &Store{mod: mygo.Secrets.Service(Service)}
}

var _ config.SecretStore = (*Store)(nil)

// Get reads a secret.
func (s *Store) Get(key string) (string, error) {
	v, err := s.mod.Get(key)
	if err == nil {
		s.mark(true, nil)
		return string(v), nil
	}
	if errors.Is(err, mygo.ErrSecretNotFound) {
		s.mark(true, nil)
		return "", config.ErrSecretNotFound
	}
	if errors.Is(err, errors.ErrUnsupported) {
		s.mark(false, err)
		return "", err
	}
	s.mark(true, err)
	return "", err
}

// Set writes a secret.
func (s *Store) Set(key, value string) error {
	if len(value) > mygo.MaxSecretSize {
		return fmt.Errorf("secret %q is %d bytes, more than the credential store allows (%d)", key, len(value), mygo.MaxSecretSize)
	}
	err := s.mod.Set(key, []byte(value))
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			s.mark(false, err)
		} else {
			s.mark(true, err)
		}
		return err
	}
	s.mark(true, nil)
	return nil
}

// Delete removes a secret.
func (s *Store) Delete(key string) error {
	err := s.mod.Delete(key)
	if err == nil {
		s.mark(true, nil)
		return nil
	}
	if errors.Is(err, errors.ErrUnsupported) {
		s.mark(false, err)
		return err
	}
	return err
}

// Available reports whether the credential store has worked. ok is false
// until a store operation proves otherwise; err explains a failure.
func (s *Store) Available() (ok bool, known bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available == 1, s.available != 0, s.lastErr
}

func (s *Store) mark(ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		s.available = 1
		s.lastErr = nil
		return
	}
	s.available = -1
	s.lastErr = err
}
