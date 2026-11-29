package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

func rekeyEngine(t *testing.T, key crypto.Key) crypto.Engine {
	t.Helper()
	ids, err := age.ParseIdentities(strings.NewReader(key.Identity))
	if err != nil {
		t.Fatalf("parse identity: %v", err)
	}
	recs, err := crypto.ParseRecipients([]string{key.Recipient})
	if err != nil {
		t.Fatalf("parse recipient: %v", err)
	}
	return crypto.New(recs, ids, true)
}

// setupRekeyEnv builds a repo with an identity file, a vault, and one encrypted
// dotfile, then returns the temp environment.
func setupRekeyEnv(t *testing.T, key crypto.Key) *addTestEnv {
	t.Helper()
	prefix := homePrefix()
	body := fmt.Sprintf(`schema = 1

[secrets]
identity_file = "%s/.config/dotctl/age.key"
recipients = [%q]
vault = "secrets/vault.age"

[[dotfiles]]
id = "npmrc"
source = "secrets/npmrc.age"
target = "%s/.npmrc"
encrypted = true
`, prefix, key.Recipient, prefix)
	env := newAddTestEnv(t, body)

	identity := env.home.Join(".config/dotctl/age.key")
	if err := crypto.WriteIdentityFile(context.Background(), env.fsys, identity, key); err != nil {
		t.Fatalf("write identity: %v", err)
	}
	oldEng := rekeyEngine(t, key)
	v := crypto.NewVault()
	v.Set("github_token", "ghp_old")
	if err := crypto.SaveVault(context.Background(), env.fsys, env.repo.Join("secrets/vault.age"), oldEng, v); err != nil {
		t.Fatalf("save vault: %v", err)
	}
	cipher, err := oldEng.EncryptBytes(context.Background(), []byte("registry-token"))
	if err != nil {
		t.Fatal(err)
	}
	env.seedRepo(t, "secrets/npmrc.age", string(cipher), 0o600)
	return env
}

func TestSecretRekeyWithRecipient(t *testing.T) {
	oldKey, _ := crypto.GenerateKey()
	env := setupRekeyEnv(t, oldKey)
	newKey, _ := crypto.GenerateKey()

	if err := runSecretRekey(context.Background(), env.cfg, secretRekeyOptions{recipient: newKey.Recipient}); err != nil {
		t.Fatalf("rekey: %v", err)
	}

	m := env.readManifest(t)
	if len(m.Secrets.Recipients) != 1 || m.Secrets.Recipients[0] != newKey.Recipient {
		t.Errorf("recipients = %v", m.Secrets.Recipients)
	}
	if m.Secrets.Passphrase {
		t.Error("passphrase mode should be disabled")
	}
	if m.Secrets.IdentityFile != homePrefix()+"/.config/dotctl/age.key" {
		t.Errorf("identity_file changed unexpectedly: %q", m.Secrets.IdentityFile)
	}

	newEng := rekeyEngine(t, newKey)
	vault, err := crypto.LoadVault(context.Background(), env.fsys, env.repo.Join("secrets/vault.age"), newEng)
	if err != nil {
		t.Fatalf("new identity cannot read vault: %v", err)
	}
	if got, _ := vault.Get("github_token"); got != "ghp_old" {
		t.Errorf("vault token = %q", got)
	}
	cipher := env.read(t, env.repo.Join("secrets/npmrc.age"))
	plain, err := newEng.DecryptBytes(context.Background(), cipher)
	if err != nil || string(plain) != "registry-token" {
		t.Fatalf("new identity decrypt = %q, %v", plain, err)
	}
	oldEng := rekeyEngine(t, oldKey)
	if _, err := oldEng.DecryptBytes(context.Background(), cipher); err == nil {
		t.Error("old identity still decrypts the rekeyed file")
	}
	assertNoRepoRekeyTemps(t, env)
}

func TestSecretRekeyGenerate(t *testing.T) {
	oldKey, _ := crypto.GenerateKey()
	env := setupRekeyEnv(t, oldKey)
	identity := env.home.Join(".config/dotctl/new-age.key")

	if err := runSecretRekey(context.Background(), env.cfg, secretRekeyOptions{
		generate: true,
		keyOut:   identity.String(),
	}); err != nil {
		t.Fatalf("rekey --generate: %v", err)
	}

	m := env.readManifest(t)
	if m.Secrets.IdentityFile != homePrefix()+"/.config/dotctl/new-age.key" {
		t.Errorf("identity_file = %q", m.Secrets.IdentityFile)
	}
	keyData := env.read(t, identity)
	ids, err := age.ParseIdentities(strings.NewReader(string(keyData)))
	if err != nil {
		t.Fatalf("parse generated identity: %v", err)
	}
	recs, err := crypto.ParseRecipients(m.Secrets.Recipients)
	if err != nil {
		t.Fatal(err)
	}
	eng := crypto.New(recs, ids, true)
	cipher := env.read(t, env.repo.Join("secrets/npmrc.age"))
	plain, err := eng.DecryptBytes(context.Background(), cipher)
	if err != nil || string(plain) != "registry-token" {
		t.Fatalf("generated identity decrypt = %q, %v", plain, err)
	}
	if _, err := rekeyEngine(t, oldKey).DecryptBytes(context.Background(), cipher); err == nil {
		t.Error("old identity still decrypts after key generation")
	}
}

func TestSecretRekeyPromptsForGenerate(t *testing.T) {
	oldKey, _ := crypto.GenerateKey()
	env := setupRekeyEnv(t, oldKey)
	identity := env.home.Join(".config/dotctl/prompted.key")
	env.cfg.In = strings.NewReader("generate\n")

	if err := runSecretRekey(context.Background(), env.cfg, secretRekeyOptions{
		keyOut: identity.String(),
	}); err != nil {
		t.Fatalf("prompted rekey: %v", err)
	}
	if !env.exists(identity) {
		t.Error("prompted generate did not write an identity file")
	}
	if !strings.Contains(env.out.String(), "generated a new age key pair") {
		t.Errorf("output = %q", env.out.String())
	}
}

func TestSecretRekeyDryRunChangesNothing(t *testing.T) {
	oldKey, _ := crypto.GenerateKey()
	env := setupRekeyEnv(t, oldKey)
	newKey, _ := crypto.GenerateKey()
	before := string(env.read(t, env.repo.Join("secrets/npmrc.age")))
	vaultBefore := string(env.read(t, env.repo.Join("secrets/vault.age")))

	env.cfg.DryRun = true
	env.cfg.fsys = fs.NewDryRunFS(env.fsys)
	if err := runSecretRekey(context.Background(), env.cfg, secretRekeyOptions{recipient: newKey.Recipient}); err != nil {
		t.Fatalf("dry rekey: %v", err)
	}
	if got := string(env.read(t, env.repo.Join("secrets/npmrc.age"))); got != before {
		t.Error("dry run modified the encrypted file")
	}
	if got := string(env.read(t, env.repo.Join("secrets/vault.age"))); got != vaultBefore {
		t.Error("dry run modified the vault")
	}
	m := env.readManifest(t)
	if len(m.Secrets.Recipients) != 1 || m.Secrets.Recipients[0] != oldKey.Recipient {
		t.Errorf("dry run changed recipients: %v", m.Secrets.Recipients)
	}
}

func assertNoRepoRekeyTemps(t *testing.T, env *addTestEnv) {
	t.Helper()
	err := env.fsys.WalkDir(context.Background(), env.repo, func(p path.AbsPath, _ fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(p.Base(), ".rekey-") {
			t.Errorf("leftover temp file %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}
