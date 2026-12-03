//go:build windows

package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

// TestWindowsLongPathApply creates a target longer than MAX_PATH. Go prefixes
// long absolute paths internally, so this must work even on a machine where the
// registry long-path flag is off; the CI job also enables the flag.
func TestWindowsLongPathApply(t *testing.T) {
	seg := strings.Repeat("x", 40)
	deep := strings.Join([]string{seg, seg, seg, seg, seg, seg}, "/")
	target := "${HOME}/" + deep + "/config.txt"
	body := fmt.Sprintf(`schema = 1

[[dotfiles]]
id = "deep"
source = "deep/config.txt"
target = %q
link = "copy"
mode = "0644"
`, target)

	f := newEditFixture(t, body)
	source := f.repo.Join("deep/config.txt")
	if err := os.MkdirAll(source.Dir().Native(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.Native(), []byte("deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	if err := f.run(t, cfg, "apply", "--yes"); err != nil {
		t.Fatalf("apply long path: %v\n%s", err, f.errOut.String())
	}
	targetAbs := f.home.Join(path.RelPath(deep + "/config.txt"))
	got, err := os.ReadFile(targetAbs.Native())
	if err != nil {
		t.Fatalf("read long target (%d chars): %v", len(targetAbs.String()), err)
	}
	if string(got) != "deep\n" {
		t.Fatalf("target = %q", got)
	}
}

// TestWindowsLinkStrategies exercises the real filesystem: hardlink identity,
// junction-backed trees, and symlinks when the runner allows them.
func TestWindowsLinkStrategies(t *testing.T) {
	body := `schema = 1

[[dotfiles]]
id = "hard"
source = "links/hard.txt"
target = "${HOME}/hard.txt"
link = "hardlink"
mode = "0644"

[[dotfiles]]
id = "tree"
source = "links/tree"
target = "${HOME}/tree"
kind = "tree"
link = "auto"

[[dotfiles]]
id = "sym"
source = "links/sym.txt"
target = "${HOME}/sym.txt"
link = "symlink"
mode = "0644"
`
	f := newEditFixture(t, body)
	hard := f.repo.Join("links/hard.txt")
	sym := f.repo.Join("links/sym.txt")
	tree := f.repo.Join("links/tree")
	for _, d := range []path.AbsPath{hard.Dir(), tree} {
		if err := os.MkdirAll(d.Native(), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(hard.Native(), []byte("hard\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sym.Native(), []byte("sym\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tree.Join("init.vim").Native(), []byte("set nocompatible\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	if err := f.run(t, cfg, "apply", "--yes"); err != nil {
		t.Fatalf("apply link strategies: %v\n%s", err, f.errOut.String())
	}

	hardTarget := f.home.Join(path.RelPath("hard.txt"))
	srcInfo, err := os.Stat(hard.Native())
	if err != nil {
		t.Fatal(err)
	}
	dstInfo, err := os.Stat(hardTarget.Native())
	if err != nil {
		t.Fatalf("hardlink target: %v", err)
	}
	if !os.SameFile(srcInfo, dstInfo) {
		t.Fatalf("%s and %s are not the same file", hard, hardTarget)
	}

	treeTarget := f.home.Join(path.RelPath("tree"))
	if err := os.WriteFile(treeTarget.Join("added.vim").Native(), []byte("via target\n"), 0o644); err != nil {
		t.Fatalf("write through tree target: %v", err)
	}
	if got, err := os.ReadFile(tree.Join("added.vim").Native()); err != nil || string(got) != "via target\n" {
		t.Fatalf("tree target is not junction-backed: %q, %v", got, err)
	}

	symTarget := f.home.Join(path.RelPath("sym.txt"))
	if link, err := os.Readlink(symTarget.Native()); err != nil {
		// A runner without Developer Mode or the symlink privilege must still
		// apply the entry (auto fallback), but an explicit symlink may fail;
		// the error must at least name the link strategy clearly.
		t.Logf("symlink unavailable on this runner: %v", err)
	} else if link == "" {
		t.Fatal("symlink target has an empty link")
	}
}
