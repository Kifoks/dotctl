package apply

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/template"
)

// volFS reports a different volume root for repository paths, reproducing a
// repo that lives on another disk than the home directory.
type volFS struct {
	*memfs.FS
}

func (v volFS) VolumeInfo(ctx context.Context, p path.AbsPath) (fs.VolumeInfo, error) {
	root := path.AbsPath("/home-vol")
	if strings.HasPrefix(p.String(), "/repo") {
		root = "/repo-vol"
	}
	return fs.VolumeInfo{Root: root, SymlinkOK: true, HardlinkOK: true, MaxPathLen: 4096}, nil
}

// failLinkFS refuses to create hard links, like os.Link returning EXDEV.
type failLinkFS struct {
	*memfs.FS
}

func (f failLinkFS) Link(ctx context.Context, oldp, newp path.AbsPath) error {
	return &os.LinkError{Op: "link", Old: oldp.String(), New: newp.String(), Err: errors.New("invalid cross-device link")}
}

func TestPlanHardlinkFallsBackToCopyAcrossVolumes(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("shell/bashrc"), "export A=1\n", 0o644); err != nil {
		t.Fatal(err)
	}
	target := path.AbsPath("/home/user/.bashrc")
	entry := manifest.Entry{
		ID: "bashrc", Source: "shell/bashrc", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkHardlink, Newline: "preserve",
	}
	eng := New(Engine{
		FS: volFS{m}, Repo: repo, Home: "/home/user", OS: "linux", Arch: "amd64", Profile: "personal",
		Caps:     platform.Capabilities{Symlink: true, Hardlink: true, MaxPathLen: 4096},
		Renderer: template.New(template.Options{}),
	})
	plan, err := eng.Plan(ctx, testPlanResolved(entry), Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	ep := plan.Entries[0]
	if len(ep.Actions) == 0 || ep.Actions[len(ep.Actions)-1].Kind != ActionWrite {
		t.Fatalf("actions = %+v, want a copy write as the last action", ep.Actions)
	}
	for _, a := range ep.Actions {
		if a.Kind == ActionHardlink {
			t.Fatalf("actions = %+v, want no hard link across volumes", ep.Actions)
		}
	}
	if !strings.Contains(strings.Join(ep.Notes, " "), "different volumes") {
		t.Errorf("notes = %v, want a cross-volume explanation", ep.Notes)
	}
}

func TestHardlinkFailureKeepsExistingTarget(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	src := path.AbsPath("/repo/shell/bashrc")
	target := path.AbsPath("/home/user/.bashrc")
	if err := m.SeedFile(src, "from repo\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(target, "user data\n", 0o644); err != nil {
		t.Fatal(err)
	}
	eng := New(Engine{FS: failLinkFS{m}, Repo: "/repo", Home: "/home/user"})
	if err := eng.linkAtomic(ctx, src, target); err == nil {
		t.Fatal("linkAtomic succeeded, want an error")
	}
	got, err := m.ReadFile(ctx, target)
	if err != nil {
		t.Fatalf("target disappeared after the failed hard link: %v", err)
	}
	if string(got) != "user data\n" {
		t.Errorf("target content = %q, want the original bytes", got)
	}
}

func TestPlanSkipsNonEmptyDirWhenSwitchingToLink(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("nvim/init.vim"), "set number\n", 0o644); err != nil {
		t.Fatal(err)
	}
	target := path.AbsPath("/home/user/.config/nvim")
	if err := m.SeedFile(target.Join("user.vim"), "local\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "nvim", Source: "nvim", Target: target,
		Kind: manifest.KindTree, Mode: 0o644, Link: manifest.LinkSymlink, Newline: "preserve",
	}
	eng := testPlanEngine(t, m, repo, nil)
	plan, err := eng.Plan(ctx, testPlanResolved(entry), Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	ep := plan.Entries[0]
	if !ep.Skip {
		t.Fatalf("entry not skipped: %+v", ep)
	}
	if !strings.Contains(ep.SkipReason, "non-empty directory") {
		t.Errorf("skip reason = %q, want a directory explanation", ep.SkipReason)
	}
	if !strings.Contains(strings.Join(ep.Notes, " "), `link = "copy"`) {
		t.Errorf("notes = %v, want an actionable hint", ep.Notes)
	}
}

func TestBackupRestoresDirectoryContents(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	dir := path.AbsPath("/home/user/.config/nvim")
	if err := m.SeedFile(dir.Join("init.vim"), "set number\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(dir.Join("lua/plugins.lua"), "return {}\n", 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := m.Lstat(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBackup(m, "/home/user/.local/state/dotctl/backups")
	snap, err := b.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SaveTarget(ctx, snap, dir, info); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveAll(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Restore(ctx, snap.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	for _, rel := range []string{"init.vim", "lua/plugins.lua"} {
		got, err := m.ReadFile(ctx, dir.Join(path.RelPath(rel)))
		if err != nil {
			t.Fatalf("restore lost %s: %v", rel, err)
		}
		if len(got) == 0 {
			t.Errorf("%s restored empty", rel)
		}
	}
}
