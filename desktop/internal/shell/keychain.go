package shell

import (
	"errors"
	"sync"

	"github.com/zalando/go-keyring"
)

// ErrNoSecret is returned when the keychain holds no secret for an account.
var ErrNoSecret = errors.New("shell: no secret in the keychain")

// Keychain stores secrets in the operating system's credential store. The
// shell keeps the factory token only here: never in a file, never in the web
// view.
type Keychain interface {
	Get(service, account string) (string, error)
	Set(service, account, secret string) error
	Delete(service, account string) error
}

// SystemKeychain is the OS keychain through go-keyring: the macOS Keychain
// (via /usr/bin/security), the Windows Credential Manager, or the Secret
// Service on Linux.
type SystemKeychain struct{}

func (SystemKeychain) Get(service, account string) (string, error) {
	s, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoSecret
	}
	return s, err
}

func (SystemKeychain) Set(service, account, secret string) error {
	return keyring.Set(service, account, secret)
}

func (SystemKeychain) Delete(service, account string) error {
	err := keyring.Delete(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// MemoryKeychain is an in-process Keychain for tests.
type MemoryKeychain struct {
	mu sync.Mutex
	m  map[string]string
}

func (k *MemoryKeychain) Get(service, account string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s, ok := k.m[service+"\x00"+account]
	if !ok {
		return "", ErrNoSecret
	}
	return s, nil
}

func (k *MemoryKeychain) Set(service, account, secret string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[service+"\x00"+account] = secret
	return nil
}

func (k *MemoryKeychain) Delete(service, account string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, service+"\x00"+account)
	return nil
}
