package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/path"
)

type editFixture struct {
	root     path.AbsPath
	home     path.AbsPath
	repo     path.AbsPath
	stateDir path.AbsPath
	out      bytes.Buffer
	errOut   bytes.Buffer
}

func newEditFixture(t *testing.T, manifestBody string) *editFixture {
	t.Helper()
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	f := &editFixture{
		root:     root,
		home:     root.Join("home"),
		repo:     root.Join("repo"),
		stateDir: root.Join("state"),
	}
	for _, d := range []path.AbsPath{f.home, f.repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", f.home.Native())
	t.Setenv("USERPROFILE", f.home.Native())
	if err := os.WriteFile(f.repo.Join("manifest.toml").Native(), []byte(manifestBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *editFixture) run(t *testing.T, cfg *Config, args ...string) error {
	t.Helper()
	cmd := NewRoot(cfg)
	cmd.SetOut(&f.out)
	cmd.SetErr(&f.errOut)
	cmd.SetArgs(append(args, "--repo", f.repo.Native(), "--state-dir", f.stateDir.Native(), "--no-color"))
	return cmd.ExecuteContext(context.Background())
}

func TestEditPlainSource(t *testing.T) {
	const body = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"
link = "copy"
`
	f := newEditFixture(t, body)
	source := f.repo.Join("git/gitconfig")
	if err := os.MkdirAll(source.Dir().Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.Native(), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars: map[string]string{},
		Editor: func(p string) error {
			if p != source.Native() {
				t.Fatalf("editor opened %q, want %q", p, source.Native())
			}
			return os.WriteFile(p, []byte("new\n"), 0o644)
		},
	}
	if err := f.run(t, cfg, "edit", "gitconfig"); err != nil {
		t.Fatalf("edit: %v\n%s", err, f.errOut.String())
	}
	got, err := os.ReadFile(source.Native())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new\n" {
		t.Fatalf("source = %q, want the editor's content", got)
	}
	if !strings.Contains(f.out.String(), "apply --only gitconfig") {
		t.Errorf("output does not point at the apply step: %q", f.out.String())
	}
}

func TestEditApplyPublishesChange(t *testing.T) {
	const body = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"
link = "copy"
`
	f := newEditFixture(t, body)
	source := f.repo.Join("git/gitconfig")
	if err := os.MkdirAll(source.Dir().Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.Native(), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.home.Join(".gitconfig").Native(), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars: map[string]string{},
		Editor: func(p string) error {
			return os.WriteFile(p, []byte("new\n"), 0o644)
		},
	}
	if err := f.run(t, cfg, "edit", "gitconfig", "--apply", "--yes"); err != nil {
		t.Fatalf("edit --apply: %v\n%s", err, f.errOut.String())
	}
	got, err := os.ReadFile(f.home.Join(".gitconfig").Native())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new\n" {
		t.Fatalf("target = %q, want the edited content applied", got)
	}
}

func TestEditEncryptedSourceRoundTrips(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOTCTL_AGE_KEY", key.Identity)
	recipients, err := crypto.ParseRecipients([]string{key.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cipher, err := crypto.New(recipients, nil, true).EncryptBytes(ctx, []byte("old secret\n"))
	if err != nil {
		t.Fatal(err)
	}

	body := `schema = 1

[secrets]
recipients = ["` + key.Recipient + `"]

[[dotfiles]]
id = "secret"
source = "secret/env.age"
target = "${HOME}/.env"
encrypted = true
link = "copy"
`
	f := newEditFixture(t, body)
	source := f.repo.Join("secret/env.age")
	if err := os.MkdirAll(source.Dir().Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.Native(), cipher, 0o644); err != nil {
		t.Fatal(err)
	}

	var editedPath string
	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars:           map[string]string{},
		DisableKeyring: true,
		Editor: func(p string) error {
			editedPath = p
			if p == source.Native() {
				t.Fatal("the editor received the ciphertext path")
			}
			plain, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if string(plain) != "old secret\n" {
				t.Fatalf("plaintext = %q, want the decrypted content", plain)
			}
			return os.WriteFile(p, []byte("new secret\n"), 0o600)
		},
	}
	if err := f.run(t, cfg, "edit", "secret"); err != nil {
		t.Fatalf("edit: %v\n%s", err, f.errOut.String())
	}
	if editedPath == "" {
		t.Fatal("editor was not called")
	}
	if _, err := os.Stat(editedPath); !os.IsNotExist(err) {
		t.Errorf("temporary plaintext %s was not removed", editedPath)
	}

	identities, err := age.ParseIdentities(strings.NewReader(key.Identity))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.New(nil, identities, true).DecryptBytes(ctx, mustReadFile(t, source.Native()))
	if err != nil {
		t.Fatalf("decrypt edited source: %v", err)
	}
	if string(plain) != "new secret\n" {
		t.Fatalf("decrypted source = %q", plain)
	}
}

func TestEditTreeRejected(t *testing.T) {
	const body = `schema = 1

[[dotfiles]]
id = "vim"
source = "vim"
target = "${HOME}/.vim"
kind = "tree"
`
	f := newEditFixture(t, body)
	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	err := f.run(t, cfg, "edit", "vim")
	if err == nil || !strings.Contains(err.Error(), "directory entry") {
		t.Fatalf("err = %v, want a directory-entry rejection", err)
	}
}

func TestEditDryRunDoesNotOpenEditor(t *testing.T) {
	const body = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"
`
	f := newEditFixture(t, body)
	source := f.repo.Join("git/gitconfig")
	if err := os.MkdirAll(source.Dir().Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.Native(), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	cfg := &Config{
		Out: &f.out, Err: &f.errOut, In: strings.NewReader(""),
		Vars:   map[string]string{},
		Editor: func(string) error { called = true; return nil },
	}
	if err := f.run(t, cfg, "edit", "gitconfig", "--dry-run"); err != nil {
		t.Fatalf("edit --dry-run: %v", err)
	}
	if called {
		t.Fatal("dry run opened the editor")
	}
	if !strings.Contains(f.out.String(), "would edit") {
		t.Errorf("dry run output = %q", f.out.String())
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
