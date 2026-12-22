package platform

import (
	"errors"
	"runtime"
	"sync"
)

// SecretStore keeps one secret in the system's own store: the macOS
// Keychain, Windows Credential Manager, or Secret Service on Linux. There's
// no plaintext fallback (ADR-008).
type SecretStore interface {
	// Get returns ErrNoSecret if nothing is stored.
	Get() (string, error)
	Set(secret string) error
	// Delete succeeds if nothing is stored.
	Delete() error
}

var (
	// ErrNoSecret means the store holds nothing under this name.
	ErrNoSecret = errors.New("no secret stored")
	// ErrNoSecretStore means this system has no secret store running, as on
	// some Linux desktops.
	ErrNoSecretStore = errors.New("this system has no secret store")
)

// SecretName says which secret a store holds.
type SecretName struct {
	Service string // "com.starvault.app"
	Account string // "github-token"
	Label   string // what the system's own window shows
}

// GitHubToken is where StarVault keeps the GitHub token.
var GitHubToken = SecretName{Service: "com.starvault.app", Account: "github-token", Label: "StarVault GitHub token"}

// SecretStoreName is what people call this system's store.
func SecretStoreName() string {
	switch runtime.GOOS {
	case "darwin":
		return "the Keychain"
	case "windows":
		return "Credential Manager"
	default:
		return "the keyring"
	}
}

// NewSecretStore returns the system's store for one secret.
func NewSecretStore(n SecretName) SecretStore { return systemSecret{n} }

// MemorySecret keeps a secret for as long as the process runs. Development
// builds and tests use it, so they never touch the system's store.
type MemorySecret struct {
	mu     sync.Mutex
	secret string
	// Err, if set, is what every call returns: a system without a store.
	Err error
}

func (m *MemorySecret) Get() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return "", m.Err
	}
	if m.secret == "" {
		return "", ErrNoSecret
	}
	return m.secret, nil
}

func (m *MemorySecret) Set(s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	m.secret = s
	return nil
}

func (m *MemorySecret) Delete() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secret = ""
	return m.Err
}
