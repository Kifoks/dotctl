package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/tui"
)

func fancyConfig(out *bytes.Buffer) *Config {
	cfg := &Config{Out: out, Err: out, In: strings.NewReader("")}
	cfg.view = &tui.UI{
		Out: out, Err: out, In: cfg.In,
		Fancy: true, Color: true,
		Styles: tui.NewStyles(out, true),
	}
	return cfg
}

func TestRenderDiffFancyHasHeaderAndColor(t *testing.T) {
	var out bytes.Buffer
	cfg := fancyConfig(&out)
	unified, _ := apply.UnifiedDiff("a/f", "b/f", []byte("old\nkeep\n"), []byte("new\nkeep\n"))
	d := &apply.DiffSet{Files: []apply.FileDiff{{
		Kind: "update", Target: path.AbsPath("/home/user/f"), Unified: unified,
	}}}
	got := cfg.renderDiff(d)
	for _, want := range []string{"update", "/home/user/f", "\x1b[", "-old", "+new"} {
		if !strings.Contains(got, want) {
			t.Errorf("fancy diff missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "update") > strings.Index(got, "@@") {
		t.Errorf("file header should precede the hunk:\n%s", got)
	}
	t.Logf("\n%s", got)
}

func TestRenderDiffPlainHasNoHeaderOrColor(t *testing.T) {
	var out bytes.Buffer
	cfg := &Config{Out: &out, Err: &out, In: strings.NewReader("")}
	unified, _ := apply.UnifiedDiff("a/f", "b/f", []byte("old\n"), []byte("new\n"))
	d := &apply.DiffSet{Files: []apply.FileDiff{{
		Kind: "update", Target: path.AbsPath("/home/user/f"), Unified: unified,
	}}}
	got := cfg.renderDiff(d)
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("plain diff has ANSI: %q", got)
	}
	if strings.Contains(got, " update  ") {
		t.Fatalf("plain diff should not contain a decorated header: %q", got)
	}
	if !strings.Contains(got, "-old") || !strings.Contains(got, "+new") {
		t.Fatalf("plain diff missing changes: %q", got)
	}
}

func TestStatusTableFancy(t *testing.T) {
	var out bytes.Buffer
	cfg := fancyConfig(&out)
	plan := &apply.Plan{Entries: []apply.EntryPlan{
		{Entry: manifestEntry("bashrc", "/home/user/.bashrc")},
		{Entry: manifestEntry("gitconfig", "/home/user/.gitconfig"), Actions: []apply.Action{{Kind: apply.ActionWrite}}},
		{Entry: manifestEntry("nvim", "/home/user/.config/nvim"), Skip: true, SkipReason: "requires admin"},
	}}
	cfg.home = path.AbsPath("/home/user")
	got := cfg.statusTable(plan)
	for _, want := range []string{"╭", "bashrc", "~/.bashrc", "[ IN SYNC ]", "[ MODIFIED ]", "[ SKIPPED ]", "\x1b["} {
		if !strings.Contains(got, want) {
			t.Errorf("status table missing %q:\n%s", want, got)
		}
	}
	t.Logf("\n%s", got)
}

func manifestEntry(id, target string) manifest.Entry {
	return manifest.Entry{ID: id, Target: path.AbsPath(target)}
}
