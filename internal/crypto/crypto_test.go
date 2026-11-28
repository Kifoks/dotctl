package crypto_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/path"
)

func engineFor(t *testing.T, key crypto.Key) *crypto.Engine {
	t.Helper()
	ids, err := age.ParseIdentities(strings.NewReader(key.Identity))
	if err != nil {
		t.Fatalf("parse identity: %v", err)
	}
	recs, err := crypto.ParseRecipients([]string{key.Recipient})
	if err != nil {
		t.Fatalf("parse recipients: %v", err)
	}
	return crypto.New(recs, ids, true)
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	ctx := context.Background()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	eng := engineFor(t, key)

	cipher, err := eng.EncryptBytes(ctx, []byte("ghp_supersecret"))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !strings.HasPrefix(string(cipher), "-----BEGIN AGE ENCRYPTED FILE-----") {
		t.Errorf("expected armored ciphertext, got %q", cipher[:min(40, len(cipher))])
	}
	if strings.Contains(string(cipher), "supersecret") {
		t.Fatal("ciphertext contains plaintext")
	}
	plain, err := eng.DecryptBytes(ctx, cipher)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(plain) != "ghp_supersecret" {
		t.Errorf("plaintext = %q", plain)
	}
}

func TestWrongIdentity(t *testing.T) {
	ctx := context.Background()
	right, _ := crypto.GenerateKey()
	wrong, _ := crypto.GenerateKey()
	cipher, err := engineFor(t, right).EncryptBytes(ctx, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = engineFor(t, wrong).DecryptBytes(ctx, cipher)
	if !errors.Is(err, crypto.ErrWrongIdentity) {
		t.Fatalf("expected ErrWrongIdentity, got %v", err)
	}
}

func TestTamperedCiphertext(t *testing.T) {
	ctx := context.Background()
	key, _ := crypto.GenerateKey()
	eng := engineFor(t, key)
	cipher, _ := eng.EncryptBytes(ctx, []byte("payload"))
	// Flip a payload character inside the armor body.
	body := []byte(string(cipher))
	for i, b := range body {
		if b == 'A' {
			body[i] = 'B'
			break
		}
	}
	if _, err := eng.DecryptBytes(ctx, body); err == nil {
		t.Fatal("tampered ciphertext decrypted successfully")
	}
}

func TestVaultRoundTrip(t *testing.T) {
	ctx := context.Background()
	key, _ := crypto.GenerateKey()
	eng := engineFor(t, key)
	m := memfs.New()

	v := crypto.NewVault()
	v.Set("github_token", "ghp_1")
	v.Set("wifi_psk", "hunter2")

	p := path.AbsPath("/repo/secrets/vault.age")
	if err := crypto.SaveVault(ctx, m, p, eng, v); err != nil {
		t.Fatalf("save vault: %v", err)
	}
	loaded, err := crypto.LoadVault(ctx, m, p, eng)
	if err != nil {
		t.Fatalf("load vault: %v", err)
	}
	if got, _ := loaded.Get("github_token"); got != "ghp_1" {
		t.Errorf("github_token = %q", got)
	}
	names := loaded.Names()
	if len(names) != 2 || names[0] != "github_token" {
		t.Errorf("names = %v", names)
	}
	lookup := loaded.Lookup()
	if _, err := lookup("missing"); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Errorf("expected ErrSecretNotFound, got %v", err)
	}
}

func TestScryptRoundTrip(t *testing.T) {
	ctx := context.Background()
	rec, err := crypto.ScryptRecipient("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	id, err := age.NewScryptIdentity("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	eng := crypto.New([]age.Recipient{rec}, []age.Identity{id}, true)
	cipher, err := eng.EncryptBytes(ctx, []byte("passphrase secret"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := eng.DecryptBytes(ctx, cipher)
	if err != nil || string(plain) != "passphrase secret" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
