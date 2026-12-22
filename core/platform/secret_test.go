package platform

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestMemorySecret(t *testing.T) { testSecretStore(t, &MemorySecret{}) }

// The system's real store. It runs only where STARVAULT_TEST_SECRETS=1, on
// CI's throwaway machines: a developer's keychain is never touched.
func TestSystemSecret(t *testing.T) {
	if os.Getenv("STARVAULT_TEST_SECRETS") != "1" {
		t.Skip("set STARVAULT_TEST_SECRETS=1 to use this computer's real secret store")
	}
	s := NewSecretStore(SecretName{Service: "com.starvault.test", Account: "test-token", Label: "StarVault test"})
	t.Cleanup(func() { _ = s.Delete() })
	testSecretStore(t, s)
}

func testSecretStore(t *testing.T, s SecretStore) {
	t.Helper()
	if err := s.Delete(); err != nil {
		t.Fatalf("deleting nothing: %v", err)
	}
	if v, err := s.Get(); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("nothing stored: %d characters, %v", len(v), err)
	}
	for _, secret := range []string{"first-secret", "github_pat_" + strings.Repeat("a1_", 80)} {
		if err := s.Set(secret); err != nil {
			t.Fatalf("set: %v", err)
		}
		if v, err := s.Get(); err != nil || v != secret {
			t.Fatalf("get: %d characters, %v; want %d", len(v), err, len(secret))
		}
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("after delete: %v", err)
	}
}
