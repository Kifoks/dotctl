package scan_test

import (
	"context"
	"testing"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/scan"
)

func adoptEnv(t *testing.T, target path.AbsPath, content string) (*memfs.FS, scan.AdoptConfig) {
	t.Helper()
	m := memfs.New()
	if err := m.SeedFile(target, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return m, scan.AdoptConfig{
		FS:           m,
		Repo:         path.AbsPath("/repo"),
		OS:           platform.Linux,
		Caps:         platform.Capabilities{Symlink: true, Hardlink: true},
		LinkStrategy: manifest.LinkSymlink,
		BackupDir:    path.AbsPath("/repo/.dotctl/backups"),
		Candidates: []scan.Candidate{{
			ID: "gitconfig", Source: "git/gitconfig", Target: target,
			Kind: manifest.KindFile, Managed: true,
		}},
		Entries: []manifest.Dotfile{{
			ID: "gitconfig", Source: "git/gitconfig", Target: "${HOME}/.gitconfig",
			Kind: manifest.KindFile,
		}},
	}
}

func TestAdoptCopiesAndLinks(t *testing.T) {
	const original = "[user]\nname = Me\n"
	m, cfg := adoptEnv(t, "/home/me/.gitconfig", original)
	ctx := context.Background()

	res, err := scan.Adopt(ctx, cfg)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if len(res.Adopted) != 1 || res.Adopted[0].Strategy != "symlink" {
		t.Fatalf("adopted = %+v", res.Adopted)
	}
	if res.BackupID == "" {
		t.Error("no backup snapshot recorded")
	}

	source := path.AbsPath("/repo/git/gitconfig")
	if got, err := m.ReadFile(ctx, source); err != nil || string(got) != original {
		t.Fatalf("repo source = %q, %v", got, err)
	}
	info, err := m.Lstat(ctx, "/home/me/.gitconfig")
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != fs.KindSymlink || !info.Link.Equal(source) {
		t.Errorf("target = %+v, want symlink to %s", info, source)
	}

	backup := apply.NewBackup(m, cfg.BackupDir)
	list, err := backup.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("backup list = %v, %v", list, err)
	}
	if len(list[0].Entries) != 1 || list[0].Entries[0].Target != "/home/me/.gitconfig" {
		t.Errorf("backup entries = %+v", list[0].Entries)
	}
	blob := cfg.BackupDir.Join("blobs").Join(path.RelPath(list[0].Entries[0].Blob))
	if got, err := m.ReadFile(ctx, blob); err != nil || string(got) != original {
		t.Errorf("backup blob = %q, %v", got, err)
	}
}

func TestAdoptCopyStrategy(t *testing.T) {
	const original = "same bytes"
	m, cfg := adoptEnv(t, "/home/me/.gitconfig", original)
	cfg.Caps = platform.Capabilities{}
	cfg.LinkStrategy = manifest.LinkCopy

	res, err := scan.Adopt(context.Background(), cfg)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if len(res.Adopted) != 1 || res.Adopted[0].Strategy != "copy" {
		t.Fatalf("adopted = %+v", res.Adopted)
	}
	info, err := m.Lstat(context.Background(), "/home/me/.gitconfig")
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != fs.KindFile {
		t.Errorf("target kind = %v, want regular copy", info.Kind)
	}
	if got, _ := m.ReadFile(context.Background(), "/home/me/.gitconfig"); string(got) != original {
		t.Errorf("target content = %q", got)
	}
}

func TestAdoptDoesNotOverwriteRepoWithoutForce(t *testing.T) {
	m, cfg := adoptEnv(t, "/home/me/.gitconfig", "target version\n")
	ctx := context.Background()
	source := path.AbsPath("/repo/git/gitconfig")
	if err := m.SeedFile(source, "repo version\n", 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := scan.Adopt(ctx, cfg)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if len(res.Adopted) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got, _ := m.ReadFile(ctx, source); string(got) != "repo version\n" {
		t.Errorf("repo source was overwritten without --force: %q", got)
	}
	info, _ := m.Lstat(ctx, "/home/me/.gitconfig")
	if info.Kind != fs.KindFile {
		t.Error("target was replaced despite the skip")
	}

	cfg.Force = true
	res, err = scan.Adopt(ctx, cfg)
	if err != nil {
		t.Fatalf("forced adopt: %v", err)
	}
	if len(res.Adopted) != 1 {
		t.Fatalf("forced adopted = %+v", res)
	}
	if got, _ := m.ReadFile(ctx, source); string(got) != "target version\n" {
		t.Errorf("forced repo source = %q", got)
	}
}

func TestAdoptSkipsEncryptedAndTreeEntries(t *testing.T) {
	m := memfs.New()
	if err := m.SeedFile("/home/me/.ssh/id_ed25519", "key", 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile("/home/me/.config/nvim/init.lua", "vim", 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := scan.AdoptConfig{
		FS: m, Repo: "/repo", OS: platform.Linux,
		BackupDir: "/repo/.dotctl/backups",
		Candidates: []scan.Candidate{
			{ID: "ssh-key-id_ed25519", Source: "ssh/id_ed25519.age",
				Target: "/home/me/.ssh/id_ed25519", Kind: manifest.KindFile, Managed: true},
			{ID: "nvim", Source: "editor/nvim", Target: "/home/me/.config/nvim",
				Kind: manifest.KindTree, Managed: true},
		},
		Entries: []manifest.Dotfile{
			{ID: "ssh-key-id_ed25519", Source: "ssh/id_ed25519.age",
				Target: "${HOME}/.ssh/id_ed25519", Encrypted: true},
			{ID: "nvim", Source: "editor/nvim", Target: "${HOME}/.config/nvim", Kind: manifest.KindTree},
		},
	}
	res, err := scan.Adopt(context.Background(), cfg)
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if len(res.Adopted) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("result = %+v", res)
	}
}
