package crypto

import (
	"context"
	"errors"
)

// ErrCredentialNotFound means the OS keyring holds no entry for a key.
var ErrCredentialNotFound = errors.New("crypto: keyring entry not found")

// CredStore is an operating-system secret store used to keep an age identity
// out of the repository and out of environment variables.
//
// Implementations are Windows Credential Manager and the Linux Secret Service
// (through secret-tool). Both are optional; when no backend is available the
// rest of dotctl keeps working with identity files, environment variables, and
// an interactive passphrase.
type CredStore interface {
	// Name reports the backend for diagnostics.
	Name() string
	// Get returns the secret stored for service/account.
	Get(ctx context.Context, service, account string) (string, error)
	// Set stores or replaces the secret for service/account.
	Set(ctx context.Context, service, account, secret string) error
	// Delete removes the entry. Deleting a missing entry returns
	// ErrCredentialNotFound.
	Delete(ctx context.Context, service, account string) error
}

// Keyring service and account names used for the age identity.
const (
	KeyringService = "dotctl"
	KeyringAccount = "age-identity"
)

// DefaultCredStore returns the OS keyring backend, or nil when this platform
// has none. It never fails: keyring support is optional.
func DefaultCredStore() CredStore { return defaultCredStore() }
