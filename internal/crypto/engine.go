// Package crypto implements dotctl's secret handling on top of age
// (X25519 + ChaCha20-Poly1305), with either a key file or a master password.
//
// Nothing in this package ever writes plaintext secrets to disk. Errors never
// contain plaintext or key material.
package crypto

import (
	"context"
	"errors"

	"filippo.io/age"
)

// Common crypto errors.
var (
	// ErrNoRecipients means encryption was attempted without a recipient.
	ErrNoRecipients = errors.New("crypto: no recipients configured")
	// ErrNoIdentities means decryption was attempted without an identity.
	ErrNoIdentities = errors.New("crypto: no identities available")
	// ErrCorrupt means the ciphertext is not a valid age file.
	ErrCorrupt = errors.New("crypto: corrupt or unreadable ciphertext")
	// ErrWrongIdentity means no configured identity can decrypt the file.
	ErrWrongIdentity = errors.New("crypto: no identity matches this ciphertext (wrong key or password)")
	// ErrTooLarge means the payload exceeds the configured guard.
	ErrTooLarge = errors.New("crypto: payload exceeds size limit")
)

// MaxPayload is the largest secret dotctl will read into memory.
const MaxPayload = 64 << 20 // 64 MiB

// Engine encrypts, decrypts, and rekeys secret material with age.
type Engine interface {
	// Recipients returns the configured recipients.
	Recipients() []age.Recipient
	// Identities returns the configured identities.
	Identities() []age.Identity
	// CanEncrypt reports whether the engine has a recipient.
	CanEncrypt() bool
	// CanDecrypt reports whether the engine has an identity.
	CanDecrypt() bool
	// EncryptBytes encrypts plaintext into an age file (armored by default).
	EncryptBytes(ctx context.Context, plaintext []byte) ([]byte, error)
	// DecryptBytes decrypts an age file (armored or binary).
	DecryptBytes(ctx context.Context, ciphertext []byte) ([]byte, error)
	// Rekey decrypts every target with the engine's identities and re-encrypts
	// it for the supplied recipients. Target files are replaced atomically via
	// temporary files and Rename; a failure leaves the originals untouched.
	Rekey(ctx context.Context, opts RekeyOptions) (RekeyReport, error)
}

// compile-time check that the age implementation satisfies Engine.
var _ Engine = (*ageEngine)(nil)
