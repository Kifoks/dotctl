package apply

import (
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

func sampleDiffSet() *DiffSet {
	unified, _ := UnifiedDiff("a/f", "b/f", []byte("old\nkeep\n"), []byte("new\nkeep\n"))
	return &DiffSet{Files: []FileDiff{{
		EntryID: "f",
		Target:  path.AbsPath("/home/user/f"),
		Kind:    "update",
		Unified: unified,
	}}}
}

func TestDiffSetStringIsPlainUnified(t *testing.T) {
	text := sampleDiffSet().String()
	if strings.Contains(text, "\x1b[") {
		t.Fatalf("plain diff contains ANSI: %q", text)
	}
	for _, want := range []string{"--- a/f", "+++ b/f", "-old", "+new", " keep"} {
		if !strings.Contains(text, want) {
			t.Errorf("plain diff missing %q:\n%s", want, text)
		}
	}
}

func TestDiffSetRenderUsesStyleHooks(t *testing.T) {
	tag := func(prefix string) func(string) string {
		return func(s string) string { return prefix + s + "|" }
	}
	text := sampleDiffSet().Render(DiffStyle{
		Header:  func(f FileDiff) string { return "H:" + f.Kind + ":" + f.Target.String() },
		Added:   tag("A:"),
		Removed: tag("R:"),
		Context: tag("C:"),
		Hunk:    tag("K:"),
		Dim:     tag("D:"),
	})
	for _, want := range []string{
		"H:update:/home/user/f",
		"K:@@",
		"R:--- a/f|",
		"A:+++ b/f|",
		"R:-old|",
		"A:+new|",
		"C: keep|",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("styled diff missing %q:\n%s", want, text)
		}
	}
}

func TestDiffSetRenderNoteOnly(t *testing.T) {
	d := &DiffSet{Files: []FileDiff{{
		Kind: "link", Target: path.AbsPath("/home/user/.config"), Note: "junction",
	}}}
	plain := d.String()
	if !strings.Contains(plain, "link: /home/user/.config: junction") {
		t.Fatalf("plain note = %q", plain)
	}
	styled := d.Render(DiffStyle{
		Header: func(FileDiff) string { return "header" },
		Note:   func(s string) string { return "note:" + s },
	})
	if !strings.Contains(styled, "header") || !strings.Contains(styled, "note:  junction") {
		t.Fatalf("styled note = %q", styled)
	}
}
