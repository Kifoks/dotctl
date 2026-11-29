package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

// testHome returns a home path that path.Expand accepts on the host OS.
func testHome(t *testing.T) path.AbsPath {
	t.Helper()
	raw := "/home/user"
	if runtime.GOOS == "windows" {
		raw = "//home/user"
	}
	home, err := path.Expand(path.ExtPath(raw), path.Env{Home: raw, Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("test home: %v", err)
	}
	return home
}

func homePrefix() string {
	if runtime.GOOS == "windows" {
		return "${USERPROFILE}"
	}
	return "${HOME}"
}

// addTestEnv uses a real temporary directory so the tests exercise the same
// filesystem semantics the command sees in production.
type addTestEnv struct {
	cfg  *Config
	fsys fs.FS
	home path.AbsPath
	repo path.AbsPath
	out  *strings.Builder
	err  *strings.Builder
}

func newAddTestEnv(t *testing.T, manifestBody string) *addTestEnv {
	t.Helper()
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo := root.Join("repo")
	// Manifest targets use the same portable variables production uses, so the
	// membership check must resolve them to this temporary home.
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())
	real := fs.NewReal()
	ctx := context.Background()
	if err := real.MkdirAll(ctx, home, 0o755); err != nil {
		t.Fatalf("create home: %v", err)
	}
	if err := real.MkdirAll(ctx, repo, 0o755); err != nil {
		t.Fatalf("create repo: %v", err)
	}
	if manifestBody != "" {
		if err := real.WriteFile(ctx, repo.Join(manifest.FileName), []byte(manifestBody),
			fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
			t.Fatalf("seed manifest: %v", err)
		}
	}
	out, errOut := &strings.Builder{}, &strings.Builder{}
	cfg := &Config{
		Out:    out,
		Err:    errOut,
		In:     strings.NewReader(""),
		realFS: real,
		fsys:   real,
		repo:   repo,
		home:   home,
		Vars:   map[string]string{},
	}
	return &addTestEnv{cfg: cfg, fsys: real, home: home, repo: repo, out: out, err: errOut}
}

func (e *addTestEnv) seedHome(t *testing.T, rel, body string, mode os.FileMode) {
	t.Helper()
	p := e.home.Join(path.RelPath(rel))
	if err := e.fsys.MkdirAll(context.Background(), p.Dir(), 0o755); err != nil {
		t.Fatalf("seed %s: %v", rel, err)
	}
	if err := e.fsys.WriteFile(context.Background(), p, []byte(body), fs.WriteOptions{Mode: mode, Overwrite: true}); err != nil {
		t.Fatalf("seed %s: %v", rel, err)
	}
}

func (e *addTestEnv) seedRepo(t *testing.T, rel, body string, mode os.FileMode) {
	t.Helper()
	p := e.repo.Join(path.RelPath(rel))
	if err := e.fsys.MkdirAll(context.Background(), p.Dir(), 0o755); err != nil {
		t.Fatalf("seed repo %s: %v", rel, err)
	}
	if err := e.fsys.WriteFile(context.Background(), p, []byte(body), fs.WriteOptions{Mode: mode, Overwrite: true}); err != nil {
		t.Fatalf("seed repo %s: %v", rel, err)
	}
}

func (e *addTestEnv) read(t *testing.T, p path.AbsPath) []byte {
	t.Helper()
	data, err := e.fsys.ReadFile(context.Background(), p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return data
}

func (e *addTestEnv) exists(p path.AbsPath) bool {
	ok, err := fs.Exists(context.Background(), e.fsys, p)
	return err == nil && ok
}

func (e *addTestEnv) readManifest(t *testing.T) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse(e.read(t, e.repo.Join(manifest.FileName)))
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return m
}

func TestAddAdoptsFileAndIsIdempotent(t *testing.T) {
	const body = "schema = 1\n"
	env := newAddTestEnv(t, body)
	env.seedHome(t, ".npmrc", "registry=https://example.test\n", 0o644)

	if err := runAdd(context.Background(), env.cfg, "~/.npmrc", addOptions{}); err != nil {
		t.Fatalf("add: %v", err)
	}

	m := env.readManifest(t)
	if len(m.Dotfiles) != 1 {
		t.Fatalf("dotfiles = %d, want 1: %+v", len(m.Dotfiles), m.Dotfiles)
	}
	d := m.Dotfiles[0]
	if d.ID != "npmrc" || d.Source != "secrets/npmrc" || d.Target != homePrefix()+"/.npmrc" {
		t.Errorf("unexpected entry: %+v", d)
	}
	if d.Encrypted || d.Templated {
		t.Errorf("flags should be off: %+v", d)
	}
	if d.Mode != "0600" {
		t.Errorf("mode = %q, want 0600 for a secret-looking file", d.Mode)
	}
	if len(d.Tags) != 1 || d.Tags[0] != "secrets" {
		t.Errorf("tags = %v", d.Tags)
	}
	if got := string(env.read(t, env.repo.Join("secrets/npmrc"))); got != "registry=https://example.test\n" {
		t.Errorf("copied content = %q", got)
	}
	if !strings.Contains(env.err.String(), "plaintext") {
		t.Errorf("expected a plaintext-secret warning, got %q", env.err.String())
	}

	// Second run must not add a second entry and must say why.
	if err := runAdd(context.Background(), env.cfg, "~/.npmrc", addOptions{}); err != nil {
		t.Fatalf("second add: %v", err)
	}
	if n := len(env.readManifest(t).Dotfiles); n != 1 {
		t.Fatalf("dotfiles after second add = %d, want 1", n)
	}
	if !strings.Contains(env.out.String(), "already managed") {
		t.Errorf("output = %q, want an already-managed message", env.out.String())
	}
}

func TestAddEncryptAndTemplate(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	env := newAddTestEnv(t, "schema = 1\n\n[secrets]\nrecipients = [\""+key.Recipient+"\"]\n")
	const plaintext = "token = \"s3cr3t\"\n{{ .Profile }}\n"
	env.seedHome(t, ".npmrc", plaintext, 0o644)

	if err := runAdd(context.Background(), env.cfg, "~/.npmrc", addOptions{encrypt: true, template: true}); err != nil {
		t.Fatalf("add --encrypt --template: %v", err)
	}

	d := env.readManifest(t).Dotfiles[0]
	if d.Source != "secrets/npmrc.tmpl.age" || !d.Encrypted || !d.Templated {
		t.Fatalf("unexpected entry: %+v", d)
	}
	if d.Mode != "0600" {
		t.Errorf("mode = %q, want 0600", d.Mode)
	}

	ciphertext := env.read(t, env.repo.Join("secrets/npmrc.tmpl.age"))
	if strings.Contains(string(ciphertext), "s3cr3t") {
		t.Fatal("ciphertext contains plaintext")
	}

	ids, err := age.ParseIdentities(strings.NewReader(key.Identity))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := crypto.New(nil, ids, true).DecryptBytes(context.Background(), ciphertext)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(plain) != plaintext {
		t.Errorf("round trip = %q, want %q", plain, plaintext)
	}
}

func TestAddEncryptRequiresRecipients(t *testing.T) {
	env := newAddTestEnv(t, "schema = 1\n")
	env.seedHome(t, ".npmrc", "secret\n", 0o644)
	err := runAdd(context.Background(), env.cfg, "~/.npmrc", addOptions{encrypt: true})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 5 {
		t.Fatalf("err = %v, want exit 5", err)
	}
	if env.exists(env.repo.Join("secrets/npmrc.age")) {
		t.Error("source was written despite missing recipients")
	}
}

func TestAddDryRunWritesNothing(t *testing.T) {
	const body = "schema = 1\n"
	env := newAddTestEnv(t, body)
	env.seedHome(t, ".gitconfig", "[user]\n", 0o644)
	env.cfg.DryRun = true
	env.cfg.fsys = fs.NewDryRunFS(env.fsys)

	if err := runAdd(context.Background(), env.cfg, "~/.gitconfig", addOptions{}); err != nil {
		t.Fatalf("dry add: %v", err)
	}
	if env.exists(env.repo.Join("git/gitconfig")) {
		t.Error("dry run wrote the source file")
	}
	if data := string(env.read(t, env.repo.Join(manifest.FileName))); data != body {
		t.Errorf("dry run changed the manifest: %q", data)
	}
	if !strings.Contains(env.out.String(), "would add") {
		t.Errorf("output = %q, want 'would add'", env.out.String())
	}
}

func TestAddRejectsDirectory(t *testing.T) {
	env := newAddTestEnv(t, "schema = 1\n")
	if err := env.fsys.MkdirAll(context.Background(), env.home.Join(".config/nvim"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := runAdd(context.Background(), env.cfg, "~/.config/nvim", addOptions{})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 2 {
		t.Fatalf("err = %v, want exit 2", err)
	}
}

func TestFallbackAddSource(t *testing.T) {
	home := testHome(t)
	tests := []struct {
		name   string
		source string
		secret bool
	}{
		{".gitconfig", "git/gitconfig", false},
		{".bashrc", "shell/bashrc", false},
		{".ssh/config", "ssh/config", false},
		{".ssh/id_ed25519", "ssh/id_ed25519", true},
		{".config/nvim/init.lua", "editor/nvim/init.lua", false},
		// scan's shell detector sees .wslconfig before the WSL detector does,
		// and scan de-duplicates by target, so this is its existing mapping.
		{".wslconfig", "shell/wslconfig", false},
		{".npmrc", "secrets/npmrc", true},
		{"notes.txt", "misc/notes.txt", false},
	}
	for _, tt := range tests {
		target := home.Join(path.RelPath(tt.name))
		got := fallbackAddSource(target, home)
		if string(got.source) != tt.source {
			t.Errorf("%s: source = %q, want %q", tt.name, got.source, tt.source)
		}
		if got.secret != tt.secret {
			t.Errorf("%s: secret = %v, want %v", tt.name, got.secret, tt.secret)
		}
	}
}

func TestSplitSourceSuffixes(t *testing.T) {
	stem, suffix := splitSourceSuffixes("secrets/npmrc.tmpl.age")
	if stem != "secrets/npmrc" || suffix != ".tmpl.age" {
		t.Fatalf("got %q %q", stem, suffix)
	}
}

func TestAddSourceNeverOverwrites(t *testing.T) {
	env := newAddTestEnv(t, "schema = 1\n")
	env.seedHome(t, ".npmrc", "one\n", 0o600)
	env.seedRepo(t, "secrets/npmrc", "existing repo file\n", 0o600)

	if err := runAdd(context.Background(), env.cfg, "~/.npmrc", addOptions{}); err != nil {
		t.Fatalf("add: %v", err)
	}
	d := env.readManifest(t).Dotfiles[0]
	if d.Source != "secrets/npmrc-2" || d.ID != "npmrc-2" {
		t.Fatalf("entry = %+v, want a numbered variant", d)
	}
	if got := string(env.read(t, env.repo.Join("secrets/npmrc"))); got != "existing repo file\n" {
		t.Error("existing repository file was overwritten")
	}
}
