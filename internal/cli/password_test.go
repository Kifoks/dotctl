package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
)

func TestMasterPasswordPrefersEnvironment(t *testing.T) {
	t.Setenv(crypto.EnvPassword, "from-env")
	prompted := false
	cfg := &Config{PasswordPrompt: func() (string, error) { prompted = true; return "from-prompt", nil }}
	got, err := cfg.masterPassword()
	if err != nil {
		t.Fatalf("masterPassword: %v", err)
	}
	if got != "from-env" {
		t.Fatalf("password = %q, want the environment value", got)
	}
	if prompted {
		t.Fatal("prompted although the environment supplied a password")
	}
}

func TestMasterPasswordPromptsAndCaches(t *testing.T) {
	t.Setenv(crypto.EnvPassword, "")
	calls := 0
	cfg := &Config{PasswordPrompt: func() (string, error) {
		calls++
		return "from-prompt", nil
	}}
	for i := 0; i < 2; i++ {
		got, err := cfg.masterPassword()
		if err != nil {
			t.Fatalf("masterPassword: %v", err)
		}
		if got != "from-prompt" {
			t.Fatalf("password = %q", got)
		}
	}
	if calls != 1 {
		t.Fatalf("prompted %d times, want 1", calls)
	}
}

func TestPassphraseModeUsesInteractivePrompt(t *testing.T) {
	t.Setenv(crypto.EnvPassword, "")
	const password = "correct horse battery staple"
	rec, err := crypto.ScryptRecipient(password)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := crypto.New([]age.Recipient{rec}, nil, true).EncryptBytes(context.Background(), []byte("s3cret\n"))
	if err != nil {
		t.Fatal(err)
	}

	const body = `schema = 1

[secrets]
passphrase = true
`
	f := newEditFixture(t, body)
	source := f.repo.Join("data.age")
	if err := os.WriteFile(source.Native(), cipher, 0o600); err != nil {
		t.Fatal(err)
	}

	prompts := 0
	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars:           map[string]string{},
		DisableKeyring: true,
		PasswordPrompt: func() (string, error) {
			prompts++
			return password, nil
		},
	}
	if err := f.run(t, cfg, "secret", "decrypt", "data.age"); err != nil {
		t.Fatalf("secret decrypt: %v\n%s", err, f.errOut.String())
	}
	if got := f.out.String(); got != "s3cret\n" {
		t.Fatalf("plaintext = %q", got)
	}
	if prompts != 1 {
		t.Fatalf("prompted %d times, want 1", prompts)
	}
}

func TestPassphrasePromptFailureIsSecretError(t *testing.T) {
	t.Setenv(crypto.EnvPassword, "")
	const body = `schema = 1

[secrets]
passphrase = true
`
	f := newEditFixture(t, body)
	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars:           map[string]string{},
		DisableKeyring: true,
		PasswordPrompt: func() (string, error) { return "", errors.New("no tty") },
	}
	err := f.run(t, cfg, "secret", "list")
	if err == nil {
		t.Fatal("expected a password error")
	}
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 5 {
		t.Fatalf("err = %v, want exit code 5", err)
	}
	if !strings.Contains(err.Error(), "DOTCTL_AGE_PASSWORD") {
		t.Errorf("error does not point at the environment variable: %v", err)
	}
}
