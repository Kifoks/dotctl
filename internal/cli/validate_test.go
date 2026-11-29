package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

// validateFixture builds a repo directory with the given manifest body and
// returns the CLI arguments plus the repo path for extra fixtures.
func validateFixture(t *testing.T, body string) (args []string, repo path.AbsPath, out, errOut *bytes.Buffer) {
	t.Helper()
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo = root.Join("repo")
	for _, d := range []path.AbsPath{home, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())
	if err := os.WriteFile(repo.Join("manifest.toml").Native(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut = &bytes.Buffer{}, &bytes.Buffer{}
	return []string{"validate", "--repo", repo.Native(), "--no-color"}, repo, out, errOut
}

// runCLI executes args against a fresh Config and returns the command error.
func runCLI(t *testing.T, args []string, out, errOut *bytes.Buffer, stdin string) error {
	t.Helper()
	cfg := &Config{Out: out, Err: errOut, In: strings.NewReader(stdin), Vars: map[string]string{}}
	cmd := NewRoot(cfg)
	cmd.SetOut(out)
	cmd.SetErr(errOut)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(context.Background())
}

func exitCode(err error) int {
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	if err != nil {
		return 1
	}
	return 0
}

func TestValidateAcceptsValidManifest(t *testing.T) {
	args, repo, out, errOut := validateFixture(t, `schema = 1
default_profile = "personal"

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"

[profiles.personal]
variables = { email = "me@example.com" }
`)
	if err := os.MkdirAll(repo.Join("git").Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repo.Join("git/gitconfig").Native(), []byte("[user]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, args, out, errOut, ""); err != nil {
		t.Fatalf("validate rejected a valid manifest: %v\n%s", err, errOut.String())
	}
	if !strings.Contains(out.String(), "is valid") {
		t.Errorf("stdout = %q, want a valid message", out.String())
	}
}

func TestValidateReportsSyntaxErrorWithLine(t *testing.T) {
	args, _, out, errOut := validateFixture(t, `schema = 1

[[dotfiles]
id = "broken"
`)
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 (err=%v)", code, err)
	}
	got := errOut.String()
	if !strings.Contains(got, "TOML syntax error") {
		t.Errorf("stderr = %q, want a TOML syntax error", got)
	}
	if !strings.Contains(got, ":3") && !strings.Contains(got, ":4") {
		t.Errorf("stderr = %q, want a line reference", got)
	}
}

func TestValidateReportsAllSemanticErrors(t *testing.T) {
	args, _, out, errOut := validateFixture(t, `schema = 1
default_profile = "missing"

[[dotfiles]]
id = "same"
source = "a/file"
target = "${HOME}/.a"

[[dotfiles]]
id = "same"
source = "b/file"
target = "${HOME}/.b"

[profiles.work]
extends = "nope"
`)
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 (err=%v)", code, err)
	}
	got := errOut.String()
	for _, want := range []string{"duplicate id", `default_profile "missing"`, `extends unknown profile "nope"`} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "problem(s) found") {
		t.Errorf("stderr does not say how many problems:\n%s", got)
	}
}

func TestValidateRejectsBadTemplateAndDuplicateTarget(t *testing.T) {
	args, repo, out, errOut := validateFixture(t, `schema = 1

[[dotfiles]]
id = "one"
source = "tpl/one.tmpl"
target = "${HOME}/.same"
templated = true

[[dotfiles]]
id = "two"
source = "two"
target = "${HOME}/.same"
`)
	if err := os.MkdirAll(repo.Join("tpl").Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repo.Join("tpl/one.tmpl").Native(), []byte("{{ if }}"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 (err=%v)", code, err)
	}
	got := errOut.String()
	for _, want := range []string{"both target", "template syntax"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr missing %q:\n%s", want, got)
		}
	}
}

func TestValidateJSONListsIssues(t *testing.T) {
	args, _, out, errOut := validateFixture(t, "schema = 1\n\n[[dotfiles]]\nid = \"x\"\n")
	args = append(args, "--json")
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out.String(), `"valid": false`) || !strings.Contains(out.String(), `"issues"`) {
		t.Errorf("json = %s", out.String())
	}
}

func TestValidateHonoursTopLevelEnabledFalse(t *testing.T) {
	args, repo, out, errOut := validateFixture(t, `schema = 1

[[dotfiles]]
id = "one"
source = "one"
target = "${HOME}/.same"

[[dotfiles]]
id = "two"
source = "two"
target = "${HOME}/.same"
enabled = false
`)
	for _, name := range []string{"one", "two"} {
		if err := os.WriteFile(repo.Join(path.RelPath(name)).Native(), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := runCLI(t, args, out, errOut, ""); err != nil {
		t.Fatalf("disabled entry caused a false duplicate: %v\n%s", err, errOut.String())
	}
}

func TestValidateReportsMissingSource(t *testing.T) {
	args, _, out, errOut := validateFixture(t, `schema = 1

[[dotfiles]]
id = "gone"
source = "missing/file"
target = "${HOME}/.gone"
`)
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 (err=%v)", code, err)
	}
	if got := errOut.String(); !strings.Contains(got, "does not exist in the repository") {
		t.Errorf("stderr = %q, want a missing-source issue", got)
	}
}

func TestValidateReportsTreeSourceThatIsAFile(t *testing.T) {
	args, repo, out, errOut := validateFixture(t, `schema = 1

[[dotfiles]]
id = "tree"
source = "nvim"
target = "${HOME}/.config/nvim"
kind = "tree"
`)
	if err := os.WriteFile(repo.Join("nvim").Native(), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runCLI(t, args, out, errOut, "")
	if code := exitCode(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 (err=%v)", code, err)
	}
	if got := errOut.String(); !strings.Contains(got, "must be a directory") {
		t.Errorf("stderr = %q, want a tree-source issue", got)
	}
}
