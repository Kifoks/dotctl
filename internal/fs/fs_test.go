package fs_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/path"
)

func TestDryRunDoesNotMutate(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(target, "old", 0o644); err != nil {
		t.Fatal(err)
	}

	dry := fs.NewDryRunFS(m)
	if err := dry.WriteFile(ctx, target, []byte("new"), fs.WriteOptions{Mode: 0o600, Overwrite: true}); err != nil {
		t.Fatalf("dry-run write: %v", err)
	}

	got, err := dry.ReadFile(ctx, target)
	if err != nil || string(got) != "new" {
		t.Fatalf("overlay read = %q, %v", got, err)
	}
	base, err := m.ReadFile(ctx, target)
	if err != nil || string(base) != "old" {
		t.Fatalf("base file was mutated: %q, %v", base, err)
	}
	dryChanges := dry.Changes()
	if len(dryChanges) != 1 || dryChanges[0].Op != "write" {
		t.Fatalf("changes = %+v", dryChanges)
	}
	if !dryChanges[0].Existed {
		t.Errorf("change should record that the target existed")
	}
}

func TestDryRunCreatesParentsInOverlay(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	dry := fs.NewDryRunFS(m)
	target := path.AbsPath("/home/user/.config/nvim/init.lua")
	if err := dry.WriteFile(ctx, target, []byte("set number\n"), fs.WriteOptions{Mode: 0o644}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if ok, _ := fs.Exists(ctx, m, target.Dir()); ok {
		t.Fatal("dry run created real directories")
	}
	info, err := dry.Stat(ctx, target)
	if err != nil || info.Size != int64(len("set number\n")) {
		t.Fatalf("overlay stat = %+v, %v", info, err)
	}
	ops := map[string]int{}
	for _, c := range dry.Changes() {
		ops[c.Op]++
	}
	if ops["mkdir"] == 0 {
		t.Errorf("expected mkdir changes, got %+v", dry.Changes())
	}
}

func TestDryRunSymlinkAndRemove(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	if err := m.SeedFile("/repo/file", "x", 0o644); err != nil {
		t.Fatal(err)
	}
	dry := fs.NewDryRunFS(m)
	link := path.AbsPath("/home/user/.file")
	if err := dry.Symlink(ctx, "/repo/file", link); err != nil {
		t.Fatal(err)
	}
	info, err := dry.Lstat(ctx, link)
	if err != nil || info.Kind != fs.KindSymlink || info.Link != "/repo/file" {
		t.Fatalf("symlink overlay = %+v, %v", info, err)
	}
	if err := dry.Remove(ctx, link); err != nil {
		t.Fatal(err)
	}
	if _, err := dry.Lstat(ctx, link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed entry still visible: %v", err)
	}
}

func TestMemFSWriteRequiresParent(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	err := m.WriteFile(ctx, "/nope/file", []byte("x"), fs.WriteOptions{})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected not-exist error, got %v", err)
	}
}

func TestMemFSWalk(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	for _, p := range []path.AbsPath{"/r/a/1", "/r/a/2", "/r/b/3"} {
		if err := m.SeedFile(p, "x", 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	if err := m.WalkDir(ctx, "/r", func(p path.AbsPath, _ fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		seen = append(seen, p.String())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"/r", "/r/a", "/r/a/1", "/r/a/2", "/r/b", "/r/b/3"}
	if len(seen) != len(want) {
		t.Fatalf("walk = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("walk = %v, want %v", seen, want)
		}
	}
}
