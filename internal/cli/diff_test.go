package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

// diffFixture creates a repo with one copy-strategy entry whose target does not
// exist yet, so both diff and apply --dry-run have something to report.
func diffFixture(t *testing.T) (repo, state path.AbsPath) {
	t.Helper()
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo = root.Join("repo")
	state = root.Join("state")
	for _, d := range []path.AbsPath{home, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())
	if err := os.WriteFile(repo.Join("x").Native(), []byte("hello from repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `schema = 1

[[dotfiles]]
id = "x"
source = "x"
target = "${HOME}/.x"
link = "copy"
`
	if err := os.WriteFile(repo.Join("manifest.toml").Native(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo, state
}

func TestDiffMatchesApplyDryRun(t *testing.T) {
	repo, state := diffFixture(t)
	common := []string{"--repo", repo.Native(), "--state-dir", state.Native(), "--no-color", "--skip-packages"}

	var diffOut, diffErr, applyOut, applyErrOut bytes.Buffer
	if err := runCLI(t, append([]string{"diff"}, common...), &diffOut, &diffErr, ""); err != nil {
		t.Fatalf("diff: %v\n%s", err, diffErr.String())
	}
	if err := runCLI(t, append([]string{"apply", "--dry-run"}, common...), &applyOut, &applyErrOut, ""); err != nil {
		t.Fatalf("apply --dry-run: %v\n%s", err, applyErrOut.String())
	}
	if diffOut.String() != applyOut.String() {
		t.Errorf("diff output differs from apply --dry-run\ndiff:\n%s\napply:\n%s", diffOut.String(), applyOut.String())
	}
	if strings.Contains(diffOut.String(), "\x1b[") {
		t.Errorf("diff output contains ANSI escapes: %q", diffOut.String())
	}
	if !strings.Contains(diffOut.String(), "+hello from repo") {
		t.Errorf("diff missing the added content:\n%s", diffOut.String())
	}
}

func TestDiffSupportsOnlyFilter(t *testing.T) {
	repo, state := diffFixture(t)
	var out, errOut bytes.Buffer
	args := []string{"diff", "--repo", repo.Native(), "--state-dir", state.Native(),
		"--no-color", "--skip-packages", "--only", "other"}
	if err := runCLI(t, args, &out, &errOut, ""); err != nil {
		t.Fatalf("diff --only: %v\n%s", err, errOut.String())
	}
	if !strings.Contains(errOut.String(), "no entries match --only") {
		t.Errorf("diff --only did not explain the empty result:\n%s", errOut.String())
	}
	if strings.Contains(out.String(), "0 of 0 entries need changes") {
		t.Errorf("filtered diff reported a misleading summary:\n%s", out.String())
	}
}
