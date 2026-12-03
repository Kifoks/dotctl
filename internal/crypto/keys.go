package crypto

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// EnvKey holds an inline age identity (AGE-SECRET-KEY-1…).
const EnvKey = "DOTCTL_AGE_KEY"

// EnvKeyFile holds a path to an age identity file.
const EnvKeyFile = "DOTCTL_AGE_KEY_FILE"

// EnvPassword holds the master password for non-interactive use.
const EnvPassword = "DOTCTL_AGE_PASSWORD"

// ErrInsecureKey means an identity file is readable by other users.
var ErrInsecureKey = errors.New("crypto: identity file permissions are too open (want 0600)")

// Key is a keypair in age's textual form.
type Key struct {
	// Identity is the AGE-SECRET-KEY-1… string.
	Identity string
	// Recipient is the age1… public key string.
	Recipient string
}

// GenerateKey creates a new X25519 keypair.
func GenerateKey() (Key, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return Key{}, fmt.Errorf("crypto: generate key: %w", err)
	}
	return Key{Identity: id.String(), Recipient: id.Recipient().String()}, nil
}

// FormatIdentityFile renders the standard identity file content.
func FormatIdentityFile(k Key) []byte {
	var b strings.Builder
	b.WriteString("# created: ")
	b.WriteString(time.Now().UTC().Format(time.RFC3339))
	b.WriteString("\n# public key: ")
	b.WriteString(k.Recipient)
	b.WriteString("\n")
	b.WriteString(k.Identity)
	b.WriteString("\n")
	return []byte(b.String())
}

// WriteIdentityFile writes an identity file with mode 0600.
func WriteIdentityFile(ctx context.Context, f fs.FS, p path.AbsPath, k Key) error {
	if err := f.MkdirAll(ctx, p.Dir(), 0o700); err != nil {
		return err
	}
	return f.WriteFile(ctx, p, FormatIdentityFile(k), fs.WriteOptions{Mode: 0o600, Overwrite: false})
}

// ReadIdentityFile parses an identity file, checking permissions first.
func ReadIdentityFile(ctx context.Context, f fs.FS, p path.AbsPath, allowInsecure bool) ([]age.Identity, error) {
	info, err := f.Lstat(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("crypto: read identity file %s: %w", p, err)
	}
	if !allowInsecure && tooOpen(info.Mode) {
		return nil, fmt.Errorf("%w: %s has mode %04o", ErrInsecureKey, p, info.Mode)
	}
	data, err := f.ReadFile(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("crypto: read identity file %s: %w", p, err)
	}
	ids, err := age.ParseIdentities(strings.NewReader(string(data)))
	if err != nil {
		return nil, fmt.Errorf("crypto: parse identity file %s: %w", p, err)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("crypto: identity file %s contains no keys", p)
	}
	return ids, nil
}

// tooOpen reports whether an identity file's permission bits let other users
// read it. Windows does not expose POSIX bits (Go reports 0666 for every
// regular file), so the check is POSIX-only; on Windows the file inherits the
// user profile ACL.
func tooOpen(mode os.FileMode) bool {
	if os.PathSeparator == '\\' {
		return false
	}
	return mode&0o077 != 0
}

// ParseRecipients parses age1… recipient strings.
func ParseRecipients(list []string) ([]age.Recipient, error) {
	if len(list) == 0 {
		return nil, ErrNoRecipients
	}
	r, err := age.ParseRecipients(strings.NewReader(strings.Join(list, "\n")))
	if err != nil {
		return nil, fmt.Errorf("crypto: parse recipients: %w", err)
	}
	return r, nil
}

// Keyring describes where identities may come from, in precedence order.
type Keyring struct {
	// IdentityFile is the manifest-configured identity path (optional).
	IdentityFile path.AbsPath
	// Password is a resolved master password (optional).
	Password string
	// AllowInsecure disables the 0600 permission check.
	AllowInsecure bool
	// LookupEnv is injectable for tests; defaults to os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// CredStore overrides the OS keyring backend (tests). Nil uses the
	// platform default; set DisableKeyring to skip it entirely.
	CredStore CredStore
	// DisableKeyring skips the OS keyring even when one is available.
	DisableKeyring bool
	// KeyringService and KeyringAccount select the keyring entry. Empty values
	// use KeyringService and KeyringAccount.
	KeyringService string
	KeyringAccount string
}

// Identities resolves identities in this order:
//
//  1. DOTCTL_AGE_KEY (inline)
//  2. DOTCTL_AGE_KEY_FILE
//  3. the configured identity file
//  4. the OS keyring (Windows Credential Manager / Secret Service)
//  5. the master password (scrypt)
//
// All failures are reported together so the user can see every attempted
// source at once.
func (k *Keyring) Identities(ctx context.Context, f fs.FS) ([]age.Identity, error) {
	lookup := k.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	var attempts []string

	if v, ok := lookup(EnvKey); ok && strings.TrimSpace(v) != "" {
		ids, err := age.ParseIdentities(strings.NewReader(v))
		if err == nil && len(ids) > 0 {
			return ids, nil
		}
		attempts = append(attempts, fmt.Sprintf("%s: %v", EnvKey, err))
	}

	if v, ok := lookup(EnvKeyFile); ok && strings.TrimSpace(v) != "" {
		abs, err := path.Expand(path.ExtPath(v), path.Env{Lookup: lookup})
		if err == nil {
			ids, rerr := ReadIdentityFile(ctx, f, abs, k.AllowInsecure)
			if rerr == nil {
				return ids, nil
			}
			attempts = append(attempts, fmt.Sprintf("%s=%s: %v", EnvKeyFile, abs, rerr))
		} else {
			attempts = append(attempts, fmt.Sprintf("%s=%s: %v", EnvKeyFile, v, err))
		}
	}

	if k.IdentityFile != "" {
		ids, err := ReadIdentityFile(ctx, f, k.IdentityFile, k.AllowInsecure)
		if err == nil {
			return ids, nil
		}
		attempts = append(attempts, fmt.Sprintf("identity_file %s: %v", k.IdentityFile, err))
	}

	if store := k.credStore(); store != nil {
		service, account := k.KeyringService, k.KeyringAccount
		if service == "" {
			service = KeyringService
		}
		if account == "" {
			account = KeyringAccount
		}
		secret, err := store.Get(ctx, service, account)
		switch {
		case err == nil && strings.TrimSpace(secret) != "":
			ids, perr := age.ParseIdentities(strings.NewReader(secret))
			if perr == nil && len(ids) > 0 {
				return ids, nil
			}
			attempts = append(attempts, fmt.Sprintf("keyring (%s): %v", store.Name(), perr))
		case err != nil && !errors.Is(err, ErrCredentialNotFound):
			attempts = append(attempts, fmt.Sprintf("keyring (%s): %v", store.Name(), err))
		}
	}

	if k.Password != "" {
		id, err := age.NewScryptIdentity(k.Password)
		if err == nil {
			return []age.Identity{id}, nil
		}
		attempts = append(attempts, fmt.Sprintf("passphrase: %v", err))
	}

	if len(attempts) == 0 {
		return nil, fmt.Errorf("%w: none configured (set %s, %s, identity_file, or a passphrase)",
			ErrNoIdentities, EnvKey, EnvKeyFile)
	}
	return nil, fmt.Errorf("%w: %s", ErrNoIdentities, strings.Join(attempts, "; "))
}

// credStore returns the configured backend, the platform default, or nil.
func (k *Keyring) credStore() CredStore {
	if k.DisableKeyring {
		return nil
	}
	if k.CredStore != nil {
		return k.CredStore
	}
	return DefaultCredStore()
}

// ScryptRecipient builds a password-based recipient.
func ScryptRecipient(password string) (age.Recipient, error) {
	r, err := age.NewScryptRecipient(password)
	if err != nil {
		return nil, fmt.Errorf("crypto: passphrase recipient: %w", err)
	}
	return r, nil
}
