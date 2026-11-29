package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

func TestPortablePathVarsPerOS(t *testing.T) {
	win := portablePathVars("windows")
	if len(win) == 0 || win[0] != "APPDATA" {
		t.Errorf("windows placeholders = %v, want APPDATA first", win)
	}
	for i, name := range win {
		if name != "HOME" {
			continue
		}
		if i != len(win)-1 {
			t.Errorf("HOME at index %d in %v; keep it last so Windows never prefers it", i, win)
		}
	}
	if got := portablePathVars("linux"); len(got) != 1 || got[0] != "HOME" {
		t.Errorf("linux placeholders = %v, want [HOME]", got)
	}
}

func TestRenderPortablePathPicksMostSpecificRoot(t *testing.T) {
	home := path.AbsPath("C:/Users/me")
	appData := home.Join("AppData/Roaming")
	candidates := []portableCandidate{
		{env: "APPDATA", base: appData},
		{env: "USERPROFILE", base: home},
	}

	if got, want := renderPortablePath(appData.Join("dotctl/age.key"), candidates),
		"${APPDATA}/dotctl/age.key"; got != want {
		t.Errorf("app-data target = %q, want %q", got, want)
	}
	if got, want := renderPortablePath(home.Join(".gitconfig"), candidates),
		"${USERPROFILE}/.gitconfig"; got != want {
		t.Errorf("profile target = %q, want %q", got, want)
	}
	if got, want := renderPortablePath(path.AbsPath("/elsewhere/x"), candidates),
		"/elsewhere/x"; got != want {
		t.Errorf("unrelated target = %q, want absolute %q", got, want)
	}
}

// TestInitForceBacksUpExistingManifest guards against silently losing adopted
// entries when `init --force` replaces a manifest.
func TestInitForceBacksUpExistingManifest(t *testing.T) {
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo := root.Join("repo")
	for _, d := range []path.AbsPath{home, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())

	const oldBody = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"
`
	if err := os.WriteFile(repo.Join("manifest.toml").Native(), []byte(oldBody), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	cfg := &Config{Out: &out, Err: &errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	cmd := NewRoot(cfg)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"init", "--force", "--no-key", "--repo", repo.Native()})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("init --force: %v\n%s", err, errOut.String())
	}

	bak, err := os.ReadFile(repo.Join("manifest.toml.bak").Native())
	if err != nil {
		t.Fatalf("manifest backup: %v", err)
	}
	if string(bak) != oldBody {
		t.Errorf("backup content = %q, want %q", bak, oldBody)
	}
	if !strings.Contains(errOut.String(), "saved the old one") {
		t.Errorf("stderr = %q, want a backup warning", errOut.String())
	}
}

// TestInitIdentityFileExpands asserts that `dotctl init` writes an
// identity_file whose placeholders all exist on the host OS. HOME is absent on
// Windows, so a ${HOME} placeholder used to break every later command.
func TestInitIdentityFileExpands(t *testing.T) {
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	appData := root.Join("appdata")
	repo := root.Join("repo")
	stateDir := root.Join("state")
	for _, d := range []path.AbsPath{home, appData, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	t.Setenv("USERPROFILE", home.Native())
	t.Setenv("APPDATA", appData.Native())
	t.Setenv("LOCALAPPDATA", appData.Native())
	if runtime.GOOS == "windows" {
		// Reproduce the real failure: PowerShell has no HOME.
		oldHome, hadHome := os.LookupEnv("HOME")
		if err := os.Unsetenv("HOME"); err != nil {
			t.Fatalf("unset HOME: %v", err)
		}
		t.Cleanup(func() {
			if hadHome {
				_ = os.Setenv("HOME", oldHome)
			}
		})
	} else {
		t.Setenv("HOME", home.Native())
		t.Setenv("XDG_CONFIG_HOME", home.Join(".config").Native())
	}

	var out, errOut bytes.Buffer
	cfg := &Config{Out: &out, Err: &errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	cmd := NewRoot(cfg)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"init", "--repo", repo.Native()})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("init: %v\n%s", err, errOut.String())
	}

	data, err := os.ReadFile(repo.Join(manifest.FileName).Native())
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	m, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	ident := m.Secrets.IdentityFile
	if ident == "" {
		t.Fatal("identity_file is empty")
	}
	wantIdent := "${HOME}/.config/dotctl/age.key"
	if runtime.GOOS == "windows" {
		wantIdent = "${APPDATA}/dotctl/age.key"
	}
	if ident != wantIdent {
		t.Errorf("identity_file = %q, want %q", ident, wantIdent)
	}

	varRef := regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	for _, sub := range varRef.FindAllStringSubmatch(ident, -1) {
		if v, ok := os.LookupEnv(sub[1]); !ok || v == "" {
			t.Errorf("identity_file %q references unset variable %s", ident, sub[1])
		}
	}
	if runtime.GOOS == "windows" && strings.Contains(ident, "${HOME}") {
		t.Errorf("identity_file %q uses HOME on Windows", ident)
	}

	abs, err := path.Expand(path.ExtPath(ident), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("expand identity_file %q: %v", ident, err)
	}
	if _, err := os.Stat(abs.Native()); err != nil {
		t.Fatalf("identity file %s (from %q) not readable: %v", abs, ident, err)
	}

	// The failure surfaced on the next command, so run one.
	out.Reset()
	errOut.Reset()
	cmd.SetArgs([]string{"apply", "--dry-run", "--repo", repo.Native(), "--state-dir", stateDir.Native(), "--no-color"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("apply --dry-run after init: %v\n%s", err, errOut.String())
	}
}
