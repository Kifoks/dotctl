package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/manifest"
)

func TestManifestMigrateRewritesAndBacksUp(t *testing.T) {
	const legacy = `[profiles.personal.vars]
editor = "vim"
`
	f := newEditFixture(t, legacy)
	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	if err := f.run(t, cfg, "manifest", "migrate"); err != nil {
		t.Fatalf("manifest migrate: %v\n%s", err, f.errOut.String())
	}

	mPath := f.repo.Join("manifest.toml")
	got, err := os.ReadFile(mPath.Native())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "schema = 1") {
		t.Fatalf("migrated manifest has no schema:\n%s", got)
	}
	if !strings.Contains(string(got), "editor = 'vim'") && !strings.Contains(string(got), `editor = "vim"`) {
		t.Fatalf("migrated manifest lost the variable:\n%s", got)
	}
	if _, err := manifest.Parse(got); err != nil {
		t.Fatalf("migrated manifest does not parse: %v", err)
	}

	bak, err := os.ReadFile(f.repo.Join("manifest.toml.bak").Native())
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if string(bak) != legacy {
		t.Fatalf("backup = %q, want the original bytes", bak)
	}

	f.out.Reset()
	if err := f.run(t, cfg, "manifest", "migrate"); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if !strings.Contains(f.out.String(), "already at schema 1") {
		t.Errorf("second migrate output = %q", f.out.String())
	}
}

func TestManifestMigrateDryRunDoesNotWrite(t *testing.T) {
	const legacy = `[profiles.personal.vars]
editor = "vim"
`
	f := newEditFixture(t, legacy)
	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}
	if err := f.run(t, cfg, "manifest", "migrate", "--dry-run"); err != nil {
		t.Fatalf("manifest migrate --dry-run: %v", err)
	}
	if !strings.Contains(f.out.String(), "schema = 1") {
		t.Errorf("dry run did not print the migrated manifest: %q", f.out.String())
	}
	got, err := os.ReadFile(f.repo.Join("manifest.toml").Native())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != legacy {
		t.Fatalf("dry run rewrote the manifest:\n%s", got)
	}
	if _, err := os.Stat(f.repo.Join("manifest.toml.bak").Native()); !os.IsNotExist(err) {
		t.Fatal("dry run created a backup")
	}
}
