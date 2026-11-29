package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

// TestApplyEmptyManifestWarns covers repositories where the manifest lists no
// dotfiles at all (for example after `init` reset a scanned manifest). Apply
// must not claim "0 of 0 entries need changes" as if everything matched.
func TestApplyEmptyManifestWarns(t *testing.T) {
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo := root.Join("repo")
	stateDir := root.Join("state")
	for _, d := range []path.AbsPath{home, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())
	if err := os.WriteFile(repo.Join("manifest.toml").Native(), []byte("schema = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	cfg := &Config{Out: &out, Err: &errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	cmd := NewRoot(cfg)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	for _, args := range [][]string{
		{"apply", "--dry-run", "--repo", repo.Native(), "--state-dir", stateDir.Native(), "--no-color"},
		{"apply", "--repo", repo.Native(), "--state-dir", stateDir.Native(), "--no-color"},
	} {
		out.Reset()
		errOut.Reset()
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(errOut.String(), "defines no dotfiles") {
			t.Errorf("%v: stderr = %q, want the empty-manifest hint", args, errOut.String())
		}
		if strings.Contains(out.String(), "0 of 0 entries need changes") {
			t.Errorf("%v: reported a false success: %q", args, out.String())
		}
	}
}

// TestApplyMissingSourceIsExplicit covers the regression where a manifest
// entry pointed at a repository source that did not exist yet: apply must fail
// with a clear message, and --adopt-missing must be able to import the file.
func TestApplyMissingSourceIsExplicit(t *testing.T) {
	root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	home := root.Join("home")
	repo := root.Join("repo")
	stateDir := root.Join("state")
	for _, d := range []path.AbsPath{home, repo} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	t.Setenv("HOME", home.Native())
	t.Setenv("USERPROFILE", home.Native())

	if err := os.WriteFile(home.Join(".gitconfig").Native(), []byte("name = Repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const body = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "${HOME}/.gitconfig"
mode = "0644"
link = "copy"
`
	if err := os.WriteFile(repo.Join("manifest.toml").Native(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	cfg := &Config{Out: &out, Err: &errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	cmd := NewRoot(cfg)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)

	args := []string{"apply", "--repo", repo.Native(), "--state-dir", stateDir.Native(), "--no-color"}
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(context.Background())
	if err == nil {
		t.Fatalf("apply with a missing source succeeded:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), "Source file missing in repo") {
		t.Errorf("error %q does not name the missing source", err)
	}
	if strings.Contains(out.String(), "Already up to date") {
		t.Errorf("apply reported success with a missing source:\n%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	cmd.SetArgs(append(append([]string{}, args...), "--adopt-missing", "--yes"))
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("apply --adopt-missing: %v\n%s", err, errOut.String())
	}
	got, err := os.ReadFile(repo.Join("git/gitconfig").Native())
	if err != nil {
		t.Fatalf("adopted source missing: %v", err)
	}
	if string(got) != "name = Repo\n" {
		t.Errorf("adopted content = %q", got)
	}
}

// TestFirstApplyPreviewsAndPrompts covers the safety net: with no prior state,
// apply shows the preview and asks before writing. An empty answer means yes
// ("[Y/n]"), "n" aborts without touching the target.
func TestFirstApplyPreviewsAndPrompts(t *testing.T) {
	fixture := func(t *testing.T) (home, repo, stateDir path.AbsPath) {
		root, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
		if err != nil {
			t.Fatalf("temp dir: %v", err)
		}
		home, repo, stateDir = root.Join("home"), root.Join("repo"), root.Join("state")
		for _, d := range []path.AbsPath{home, repo} {
			if err := os.MkdirAll(d.Native(), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("HOME", home.Native())
		t.Setenv("USERPROFILE", home.Native())
		if err := os.WriteFile(repo.Join("x").Native(), []byte("first apply\n"), 0o644); err != nil {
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
		return home, repo, stateDir
	}

	t.Run("default yes", func(t *testing.T) {
		home, repo, stateDir := fixture(t)
		var out, errOut bytes.Buffer
		args := []string{"apply", "--repo", repo.Native(), "--state-dir", stateDir.Native(),
			"--no-color", "--skip-packages"}
		if err := runCLI(t, args, &out, &errOut, "\n"); err != nil {
			t.Fatalf("first apply: %v\n%s", err, errOut.String())
		}
		if !strings.Contains(out.String(), "First apply") {
			t.Errorf("missing first-apply notice:\n%s", out.String())
		}
		if _, err := os.Stat(home.Join(".x").Native()); err != nil {
			t.Errorf("target was not written after a yes answer: %v", err)
		}
	})

	t.Run("no aborts", func(t *testing.T) {
		home, repo, stateDir := fixture(t)
		var out, errOut bytes.Buffer
		args := []string{"apply", "--repo", repo.Native(), "--state-dir", stateDir.Native(),
			"--no-color", "--skip-packages"}
		err := runCLI(t, args, &out, &errOut, "n\n")
		if code := exitCode(err); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if _, statErr := os.Stat(home.Join(".x").Native()); !os.IsNotExist(statErr) {
			t.Fatalf("target was written despite a no answer: %v", statErr)
		}
	})

	t.Run("check never writes", func(t *testing.T) {
		home, repo, stateDir := fixture(t)
		var out, errOut bytes.Buffer
		args := []string{"apply", "--check", "--repo", repo.Native(), "--state-dir", stateDir.Native(),
			"--no-color", "--skip-packages"}
		err := runCLI(t, args, &out, &errOut, "")
		if code := exitCode(err); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if _, statErr := os.Stat(home.Join(".x").Native()); !os.IsNotExist(statErr) {
			t.Fatalf("--check wrote the target: %v", statErr)
		}
	})
}
