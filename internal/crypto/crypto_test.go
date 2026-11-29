package crypto_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/path"
)

func engineFor(t *testing.T, key crypto.Key) crypto.Engine {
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

func TestRekeyReencryptsVaultAndFiles(t *testing.T) {
	ctx := context.Background()
	oldKey, _ := crypto.GenerateKey()
	newKey, _ := crypto.GenerateKey()
	oldEng := engineFor(t, oldKey)
	newEng := engineFor(t, newKey)
	m := memfs.New()

	vaultPath := path.AbsPath("/repo/secrets/vault.age")
	v := crypto.NewVault()
	v.Set("github_token", "ghp_old")
	if err := crypto.SaveVault(ctx, m, vaultPath, oldEng, v); err != nil {
		t.Fatalf("save vault: %v", err)
	}
	file1 := path.AbsPath("/repo/secrets/npmrc.age")
	c1, _ := oldEng.EncryptBytes(ctx, []byte("registry-token"))
	if err := m.SeedFile(file1, string(c1), 0o600); err != nil {
		t.Fatal(err)
	}
	file2 := path.AbsPath("/repo/ssh/id_ed25519.age")
	c2, _ := oldEng.EncryptBytes(ctx, []byte("private-key"))
	if err := m.SeedFile(file2, string(c2), 0o600); err != nil {
		t.Fatal(err)
	}

	report, err := oldEng.Rekey(ctx, crypto.RekeyOptions{
		FS:            m,
		NewRecipients: newEng.Recipients(),
		Vault:         vaultPath,
		Files:         []path.AbsPath{file1, file2},
	})
	if err != nil {
		t.Fatalf("rekey: %v", err)
	}
	if !report.Vault || len(report.Files) != 2 {
		t.Fatalf("report = %+v", report)
	}

	loaded, err := crypto.LoadVault(ctx, m, vaultPath, newEng)
	if err != nil {
		t.Fatalf("new identity cannot open vault: %v", err)
	}
	if got, _ := loaded.Get("github_token"); got != "ghp_old" {
		t.Errorf("vault value = %q", got)
	}
	if _, err := crypto.LoadVault(ctx, m, vaultPath, oldEng); err == nil {
		t.Error("old identity still opens the vault")
	}

	for _, f := range []path.AbsPath{file1, file2} {
		cipher, err := m.ReadFile(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newEng.DecryptBytes(ctx, cipher); err != nil {
			t.Errorf("%s does not decrypt with the new identity: %v", f, err)
		}
		if _, err := oldEng.DecryptBytes(ctx, cipher); err == nil {
			t.Errorf("%s still decrypts with the old identity", f)
		}
	}
	assertNoRekeyTemps(t, m)
}

func TestRekeyFailureLeavesOriginals(t *testing.T) {
	ctx := context.Background()
	oldKey, _ := crypto.GenerateKey()
	newKey, _ := crypto.GenerateKey()
	oldEng := engineFor(t, oldKey)
	newEng := engineFor(t, newKey)
	m := memfs.New()

	file := path.AbsPath("/repo/secrets/npmrc.age")
	cipher, _ := oldEng.EncryptBytes(ctx, []byte("keep me"))
	if err := m.SeedFile(file, string(cipher), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := m.ReadFile(ctx, file)

	_, err := oldEng.Rekey(ctx, crypto.RekeyOptions{
		FS:            m,
		NewRecipients: newEng.Recipients(),
		Files:         []path.AbsPath{file, "/repo/secrets/missing.age"},
	})
	if err == nil {
		t.Fatal("rekey with a missing file succeeded")
	}
	after, _ := m.ReadFile(ctx, file)
	if string(after) != string(before) {
		t.Error("original was modified by a failed rekey")
	}
	if plain, err := oldEng.DecryptBytes(ctx, after); err != nil || string(plain) != "keep me" {
		t.Errorf("original no longer decrypts: %q, %v", plain, err)
	}
	assertNoRekeyTemps(t, m)
}

func TestRekeyRequiresIdentityAndRecipient(t *testing.T) {
	m := memfs.New()
	key, _ := crypto.GenerateKey()
	recipients, _ := crypto.ParseRecipients([]string{key.Recipient})
	if _, err := crypto.New(nil, nil, true).Rekey(context.Background(), crypto.RekeyOptions{
		FS: m, NewRecipients: recipients,
	}); !errors.Is(err, crypto.ErrNoIdentities) {
		t.Errorf("missing identity: %v", err)
	}
	if _, err := engineFor(t, key).Rekey(context.Background(), crypto.RekeyOptions{
		FS: m,
	}); !errors.Is(err, crypto.ErrNoRecipients) {
		t.Errorf("missing recipient: %v", err)
	}
}

func assertNoRekeyTemps(t *testing.T, m *memfs.FS) {
	t.Helper()
	err := m.WalkDir(context.Background(), "/repo", func(p path.AbsPath, _ fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(p.Base(), ".rekey-") {
			t.Errorf("leftover temp file %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
