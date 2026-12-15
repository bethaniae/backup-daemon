package secrets

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"
)

type fakeBackend struct {
	err error
}

func (f fakeBackend) Get(string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return nil, mygo.ErrSecretNotFound
}

func (f fakeBackend) Set(string, []byte) error { return f.err }
func (f fakeBackend) Delete(string) error      { return f.err }

func TestAvailableDistinguishesUnsupportedFromLocked(t *testing.T) {
	unsupported := errors.Join(errors.New("no libsecret"), errors.ErrUnsupported)
	store := newWithBackend(fakeBackend{err: unsupported})
	if _, err := store.Get("k"); err == nil {
		t.Fatal("Get succeeded on an unsupported store")
	}
	ok, known, err := store.Available()
	if ok || !known || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Available = ok=%v known=%v err=%v, want unavailable unsupported", ok, known, err)
	}

	locked := errors.New("keyring is locked")
	store = newWithBackend(fakeBackend{err: locked})
	if err := store.Set("k", "v"); err == nil {
		t.Fatal("Set succeeded on a locked store")
	}
	ok, known, err = store.Available()
	if ok || !known || errors.Is(err, errors.ErrUnsupported) || !errors.Is(err, locked) {
		t.Fatalf("Available = ok=%v known=%v err=%v, want unavailable locked error", ok, known, err)
	}
}

func TestAvailableBecomesTrueOnNotFound(t *testing.T) {
	store := newWithBackend(fakeBackend{})
	if _, err := store.Get("k"); err == nil {
		t.Fatal("expected ErrSecretNotFound-equivalent")
	}
	ok, known, err := store.Available()
	if !ok || !known || err != nil {
		t.Fatalf("Available = ok=%v known=%v err=%v, want available", ok, known, err)
	}
}
