package crypto

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	petoml "github.com/pelletier/go-toml/v2"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// ErrSecretNotFound is returned when a template asks for an undefined secret.
var ErrSecretNotFound = errors.New("crypto: secret not found in vault")

// Vault is an in-memory secret bundle. It is stored on disk only as
// age ciphertext.
type Vault struct {
	values map[string]string
}

// NewVault builds an empty vault.
func NewVault() *Vault { return &Vault{values: map[string]string{}} }

// Set stores a secret value.
func (v *Vault) Set(name, value string) { v.values[name] = value }

// Get returns a secret value.
func (v *Vault) Get(name string) (string, bool) {
	s, ok := v.values[name]
	return s, ok
}

// Names returns the sorted secret names.
func (v *Vault) Names() []string {
	out := make([]string, 0, len(v.values))
	for k := range v.values {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Len returns the number of secrets.
func (v *Vault) Len() int { return len(v.values) }

// Lookup returns a template helper that fails for unknown secrets.
func (v *Vault) Lookup() func(string) (string, error) {
	return func(name string) (string, error) {
		s, ok := v.values[name]
		if !ok {
			return "", fmt.Errorf("%w: %q", ErrSecretNotFound, name)
		}
		return s, nil
	}
}

// EncodeVault renders the plaintext TOML for a vault. The result must only be
// passed to Encrypt.
func EncodeVault(v *Vault) ([]byte, error) {
	return petoml.Marshal(v.values)
}

// ParseVault decodes plaintext vault TOML.
func ParseVault(plain []byte) (*Vault, error) {
	var values map[string]string
	if err := petoml.Unmarshal(plain, &values); err != nil {
		var de *petoml.DecodeError
		if errors.As(err, &de) {
			return nil, fmt.Errorf("crypto: vault: %s", de.String())
		}
		return nil, fmt.Errorf("crypto: vault: %w", err)
	}
	if values == nil {
		values = map[string]string{}
	}
	return &Vault{values: values}, nil
}

// LoadVault reads and decrypts a vault file. A missing vault is an empty
// vault: the first `secret add` creates it.
func LoadVault(ctx context.Context, f fs.FS, p path.AbsPath, eng *Engine) (*Vault, error) {
	cipher, err := f.ReadFile(ctx, p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewVault(), nil
		}
		return nil, fmt.Errorf("crypto: read vault %s: %w", p, err)
	}
	plain, err := eng.DecryptBytes(ctx, cipher)
	if err != nil {
		return nil, fmt.Errorf("crypto: decrypt vault %s: %w", p, err)
	}
	defer zero(plain)
	v, err := ParseVault(plain)
	if err != nil {
		return nil, fmt.Errorf("crypto: vault %s: %w", p, err)
	}
	return v, nil
}

// SaveVault encrypts and atomically writes a vault file.
func SaveVault(ctx context.Context, f fs.FS, p path.AbsPath, eng *Engine, v *Vault) error {
	plain, err := EncodeVault(v)
	if err != nil {
		return err
	}
	defer zero(plain)
	cipher, err := eng.EncryptBytes(ctx, plain)
	if err != nil {
		return err
	}
	if err := f.MkdirAll(ctx, p.Dir(), 0o700); err != nil {
		return err
	}
	return f.WriteFile(ctx, p, cipher, fs.WriteOptions{Mode: 0o600, Overwrite: true})
}

// EncryptBytesFile encrypts a plaintext repo file into ciphertext bytes.
func EncryptBytesFile(eng *Engine, plain []byte) ([]byte, error) {
	return eng.EncryptBytes(context.Background(), plain)
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
