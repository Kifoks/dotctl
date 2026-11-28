package scan_test

import (
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/scan"
)

func TestMergePreservesUserChoices(t *testing.T) {
	home := path.AbsPath("/home/me")
	existing := &manifest.Manifest{
		Schema:         1,
		DefaultProfile: "personal",
		Dotfiles: []manifest.Dotfile{{
			ID:        "gitconfig",
			Source:    "git/gitconfig",
			Target:    "${HOME}/.gitconfig",
			Encrypted: true,
			Link:      "copy",
			Mode:      "0600",
		}},
	}
	res := scan.Result{Candidates: []scan.Candidate{
		{ID: "gitconfig", Source: "git/gitconfig", Target: "/home/me/.gitconfig",
			Kind: manifest.KindFile, Detector: "git", Managed: true},
		{ID: "zshrc", Source: "shell/zshrc", Target: "/home/me/.zshrc",
			Kind: manifest.KindFile, Detector: "shell", Managed: true},
		{ID: "ssh-key-id_ed25519", Source: "ssh/id_ed25519.age", Target: "/home/me/.ssh/id_ed25519",
			Encrypted: true, Detector: "ssh", Managed: false},
	}}

	merged := scan.Merge(existing, res, platform.Linux, home)
	if len(merged.Dotfiles) != 2 {
		t.Fatalf("dotfiles = %d, want 2 (%+v)", len(merged.Dotfiles), merged.Dotfiles)
	}
	if merged.Dotfiles[0].Encrypted != true || merged.Dotfiles[0].Link != "copy" || merged.Dotfiles[0].Mode != "0600" {
		t.Errorf("user choices were overwritten: %+v", merged.Dotfiles[0])
	}
	if merged.Dotfiles[1].Target != "${HOME}/.zshrc" {
		t.Errorf("new entry target = %q", merged.Dotfiles[1].Target)
	}
	for _, d := range merged.Dotfiles {
		if strings.Contains(d.Source, "id_ed25519") {
			t.Error("unmanaged private key was merged")
		}
	}

	again := scan.Merge(merged, res, platform.Linux, home)
	if len(again.Dotfiles) != len(merged.Dotfiles) {
		t.Fatalf("merge is not idempotent: %d vs %d", len(again.Dotfiles), len(merged.Dotfiles))
	}
}

func TestMergeCreatesManifest(t *testing.T) {
	home := path.AbsPath("/home/me")
	res := scan.Result{Candidates: []scan.Candidate{
		{ID: "bashrc", Source: "shell/bashrc", Target: "/home/me/.bashrc",
			Kind: manifest.KindFile, Detector: "shell", Managed: true},
	}}
	m := scan.Merge(nil, res, platform.Linux, home)
	if m.Schema != 1 || m.DefaultProfile == "" {
		t.Fatalf("bad manifest defaults: %+v", m)
	}
	if m.Scan == nil || len(m.Scan.Include) == 0 {
		t.Error("scan config should be initialised")
	}
	if got := m.Dotfiles[0].Target; got != "${HOME}/.bashrc" {
		t.Errorf("target = %q", got)
	}
}

func TestPortableTargetOutsideHome(t *testing.T) {
	home := path.AbsPath("/home/me")
	res := scan.Result{Candidates: []scan.Candidate{
		{ID: "outside", Source: "misc/x", Target: "/etc/x", Kind: manifest.KindFile, Managed: true},
	}}
	m := scan.Merge(nil, res, platform.Linux, home)
	if got := m.Dotfiles[0].Target; got != "/etc/x" {
		t.Errorf("target = %q, want absolute", got)
	}
}
