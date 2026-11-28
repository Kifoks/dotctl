// Package crypto implements dotctl's secret handling on top of age
// (X25519 + ChaCha20-Poly1305), with either a key file or a master password.
//
// Nothing in this package ever writes plaintext secrets to disk. Errors never
// contain plaintext or key material.
package crypto

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"filippo.io/age"
	"filippo.io/age/armor"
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

// Engine encrypts and decrypts with a fixed recipient/identity set.
type Engine struct {
	recipients []age.Recipient
	identities []age.Identity
	armor      bool
}

// New builds an Engine. Armor is enabled unless explicitly disabled.
func New(recipients []age.Recipient, identities []age.Identity, asciiArmor bool) *Engine {
	return &Engine{recipients: recipients, identities: identities, armor: asciiArmor}
}

// Recipients returns the configured recipients.
func (e *Engine) Recipients() []age.Recipient { return e.recipients }

// Identities returns the configured identities.
func (e *Engine) Identities() []age.Identity { return e.identities }

// CanEncrypt reports whether the engine has a recipient.
func (e *Engine) CanEncrypt() bool { return len(e.recipients) > 0 }

// CanDecrypt reports whether the engine has an identity.
func (e *Engine) CanDecrypt() bool { return len(e.identities) > 0 }

// EncryptBytes encrypts plaintext into an age file (armored by default).
func (e *Engine) EncryptBytes(ctx context.Context, plaintext []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(e.recipients) == 0 {
		return nil, ErrNoRecipients
	}
	var dst bytes.Buffer
	var sink io.Writer = &dst
	var closer io.Closer
	if e.armor {
		aw := armor.NewWriter(&dst)
		sink = aw
		closer = aw
	}
	w, err := age.Encrypt(sink, e.recipients...)
	if err != nil {
		return nil, fmt.Errorf("crypto: encrypt: %w", err)
	}
	if _, err := w.Write(plaintext); err != nil {
		return nil, fmt.Errorf("crypto: encrypt: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("crypto: encrypt: %w", err)
	}
	if closer != nil {
		if err := closer.Close(); err != nil {
			return nil, fmt.Errorf("crypto: encrypt: %w", err)
		}
	}
	return dst.Bytes(), nil
}

// DecryptBytes decrypts an age file (armored or binary).
func (e *Engine) DecryptBytes(ctx context.Context, ciphertext []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(e.identities) == 0 {
		return nil, ErrNoIdentities
	}
	if len(ciphertext) > MaxPayload {
		return nil, ErrTooLarge
	}
	src := bytes.NewReader(ciphertext)
	var in io.Reader = src
	headerLen := len(armor.Header)
	if len(ciphertext) >= headerLen && string(ciphertext[:headerLen]) == armor.Header {
		in = armor.NewReader(src)
	}
	r, err := age.Decrypt(in, e.identities...)
	if err != nil {
		return nil, classify(err)
	}
	var out bytes.Buffer
	if _, err := io.Copy(&out, io.LimitReader(r, MaxPayload+1)); err != nil {
		return nil, classify(err)
	}
	if out.Len() > MaxPayload {
		return nil, ErrTooLarge
	}
	return out.Bytes(), nil
}

func classify(err error) error {
	var nomatch *age.NoIdentityMatchError
	switch {
	case errors.As(err, &nomatch):
		return fmt.Errorf("%w: %v", ErrWrongIdentity, err)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return fmt.Errorf("%w: truncated age file", ErrCorrupt)
	default:
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
}
