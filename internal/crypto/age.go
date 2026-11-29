package crypto

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"filippo.io/age"
	"filippo.io/age/armor"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// ageEngine is the age-backed Engine implementation.
type ageEngine struct {
	recipients []age.Recipient
	identities []age.Identity
	armor      bool
}

// New builds an Engine. Armor is enabled unless explicitly disabled.
func New(recipients []age.Recipient, identities []age.Identity, asciiArmor bool) Engine {
	return &ageEngine{recipients: recipients, identities: identities, armor: asciiArmor}
}

// Recipients returns the configured recipients.
func (e *ageEngine) Recipients() []age.Recipient { return e.recipients }

// Identities returns the configured identities.
func (e *ageEngine) Identities() []age.Identity { return e.identities }

// CanEncrypt reports whether the engine has a recipient.
func (e *ageEngine) CanEncrypt() bool { return len(e.recipients) > 0 }

// CanDecrypt reports whether the engine has an identity.
func (e *ageEngine) CanDecrypt() bool { return len(e.identities) > 0 }

// EncryptBytes encrypts plaintext into an age file (armored by default).
func (e *ageEngine) EncryptBytes(ctx context.Context, plaintext []byte) ([]byte, error) {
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
func (e *ageEngine) DecryptBytes(ctx context.Context, ciphertext []byte) ([]byte, error) {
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

// RekeyOptions describes one rekey operation.
type RekeyOptions struct {
	// FS is the filesystem holding the ciphertext files.
	FS fs.FS
	// NewRecipients are the public keys to encrypt for.
	NewRecipients []age.Recipient
	// Vault is the optional vault path to rekey.
	Vault path.AbsPath
	// Files are individual .age files to rekey.
	Files []path.AbsPath
}

// RekeyReport lists what a successful Rekey changed.
type RekeyReport struct {
	Vault bool
	Files []path.AbsPath
}

// rekeyToken returns a short random token used to keep temp names unique.
func rekeyToken() (string, error) {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		return "", fmt.Errorf("crypto: rekey: random token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// tempPath returns a sibling temp path for p, so Rename stays on one volume.
func tempPath(p path.AbsPath) (path.AbsPath, error) {
	token, err := rekeyToken()
	if err != nil {
		return "", err
	}
	name := path.RelPath("." + p.Base() + ".rekey-" + token + ".tmp")
	return p.Dir().Join(name), nil
}

func cipherMode(info fs.FileInfo) os.FileMode {
	if mode := info.Mode.Perm(); mode != 0 {
		return mode
	}
	return 0o600
}

// Rekey decrypts every target with e's identities, encrypts it for the new
// recipients, and replaces each target atomically (temp file + Rename).
//
// Every target is decrypted and staged before the first rename, so a decrypt,
// encrypt, or write failure leaves all originals untouched. If a rename itself
// fails, already-committed targets are restored from the ciphertext held in
// memory.
func (e *ageEngine) Rekey(ctx context.Context, opts RekeyOptions) (RekeyReport, error) {
	var report RekeyReport
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if len(opts.NewRecipients) == 0 {
		return report, ErrNoRecipients
	}
	if !e.CanDecrypt() {
		return report, ErrNoIdentities
	}
	if opts.FS == nil {
		return report, errors.New("crypto: rekey: no filesystem")
	}

	vaultKey := ""
	if opts.Vault != "" {
		vaultKey = opts.Vault.Key()
	}

	targets := make([]path.AbsPath, 0, len(opts.Files)+1)
	seen := map[string]bool{}
	add := func(p path.AbsPath) {
		if p == "" || seen[p.Key()] {
			return
		}
		seen[p.Key()] = true
		targets = append(targets, p)
	}
	for _, p := range opts.Files {
		add(p)
	}
	add(opts.Vault)

	if len(targets) == 0 {
		return report, nil
	}

	rekeyed := &ageEngine{recipients: opts.NewRecipients, armor: e.armor}
	cleanupCtx := context.Background()

	type stage struct {
		target path.AbsPath
		temp   path.AbsPath
		old    []byte
		mode   os.FileMode
	}
	stages := make([]stage, 0, len(targets))
	cleanup := func() {
		for _, s := range stages {
			_ = opts.FS.Remove(cleanupCtx, s.temp)
		}
	}

	// Phase 1: decrypt, re-encrypt, and write temp files. Originals are not
	// touched yet, so any failure here is cleanly reversible.
	for _, p := range targets {
		info, err := opts.FS.Lstat(ctx, p)
		if err != nil {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: %w", p, err)
		}
		if info.Kind != fs.KindFile {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: not a regular file", p)
		}
		old, err := opts.FS.ReadFile(ctx, p)
		if err != nil {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: %w", p, err)
		}
		plain, err := e.DecryptBytes(ctx, old)
		if err != nil {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: %w", p, err)
		}
		cipher, err := rekeyed.EncryptBytes(ctx, plain)
		zero(plain)
		if err != nil {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: %w", p, err)
		}
		tmp, err := tempPath(p)
		if err != nil {
			cleanup()
			return report, err
		}
		if err := opts.FS.WriteFile(ctx, tmp, cipher, fs.WriteOptions{
			Mode: cipherMode(info), Overwrite: false,
		}); err != nil {
			cleanup()
			return report, fmt.Errorf("crypto: rekey %s: write temp: %w", p, err)
		}
		stages = append(stages, stage{target: p, temp: tmp, old: old, mode: cipherMode(info)})
	}

	// Phase 2: commit. Each rename is atomic; on a mid-way failure, restore
	// what was already renamed.
	restore := func(s stage) {
		tmp, err := tempPath(s.target)
		if err != nil {
			return
		}
		if err := opts.FS.WriteFile(cleanupCtx, tmp, s.old, fs.WriteOptions{Mode: s.mode, Overwrite: true}); err != nil {
			return
		}
		_ = opts.FS.Rename(cleanupCtx, tmp, s.target)
	}
	for i, s := range stages {
		if err := opts.FS.Rename(ctx, s.temp, s.target); err != nil {
			for j := 0; j < i; j++ {
				restore(stages[j])
			}
			for j := i; j < len(stages); j++ {
				_ = opts.FS.Remove(cleanupCtx, stages[j].temp)
			}
			return report, fmt.Errorf("crypto: rekey commit %s: %w", s.target, err)
		}
		if s.target.Key() == vaultKey {
			report.Vault = true
		} else {
			report.Files = append(report.Files, s.target)
		}
	}
	return report, nil
}
