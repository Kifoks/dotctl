package tui

import (
	"bytes"
	"strings"
	"testing"
)

// TestProgressDisabledWhenNotInteractive is the CI contract: piped output gets
// no bar, no carriage returns, and no trailing spaces.
func TestProgressDisabledWhenNotInteractive(t *testing.T) {
	var out bytes.Buffer
	u := New(&out, &out, nil, true) // plain: same path as a pipe or NO_COLOR
	p := u.NewProgress("Applying", 3)
	if p.Enabled() {
		t.Fatal("progress enabled for non-interactive output")
	}
	p.Update(1, "~/.gitconfig")
	p.Finish()
	if out.Len() != 0 {
		t.Fatalf("disabled progress wrote %q", out.String())
	}
}

// TestProgressRendersItemAndCounter exercises the bar path without a real TTY
// by building the UI with Fancy set explicitly.
func TestProgressRendersItemAndCounter(t *testing.T) {
	var out bytes.Buffer
	u := &UI{
		Out: &out, Err: &out, Fancy: true, Width: 80,
		Styles: NewStyles(&out, true),
	}
	p := u.NewProgress("Applying", 2)
	if !p.Enabled() {
		t.Fatal("progress disabled on a fancy UI")
	}
	p.Update(1, "~/.gitconfig")
	p.Update(2, "~/.bashrc")
	p.Finish()
	got := out.String()
	for _, want := range []string{"Applying", "1/2", "2/2", "~/.bashrc", "\r"} {
		if !strings.Contains(got, want) {
			t.Errorf("progress output missing %q: %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "\n") {
		t.Errorf("progress did not finish on a new line: %q", got)
	}
}
