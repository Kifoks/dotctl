package tui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPlainUIOnBufferHasNoANSI(t *testing.T) {
	var out, errOut bytes.Buffer
	u := New(&out, &errOut, strings.NewReader(""), false)
	if !u.Plain() {
		t.Fatal("buffer output must be plain")
	}
	u.Success("done")
	u.Warn("careful")
	badge := u.Styles.Badge(KindSuccess, BadgeLabel("OK"))
	if strings.Contains(out.String(), "\x1b[") || strings.Contains(errOut.String(), "\x1b[") {
		t.Fatalf("plain output contains ANSI: %q / %q", out.String(), errOut.String())
	}
	if badge != "[ OK ]" {
		t.Fatalf("plain badge = %q", badge)
	}
}

func TestPlainTableAlignedWithoutBorders(t *testing.T) {
	got := PlainTable([]string{"ID", "STATUS"}, [][]string{
		{"bashrc", "[ IN SYNC ]"},
		{"gitconfig", "[ MODIFIED ]"},
	})
	if strings.Contains(got, "│") || strings.Contains(got, "╭") {
		t.Fatalf("plain table has borders:\n%s", got)
	}
	for _, want := range []string{"ID", "bashrc", "gitconfig", "[ IN SYNC ]"} {
		if !strings.Contains(got, want) {
			t.Errorf("plain table missing %q:\n%s", want, got)
		}
	}
}

func TestFancyTableUsesBordersAndColor(t *testing.T) {
	var out bytes.Buffer
	u := &UI{
		Out:    &out,
		Err:    &out,
		Fancy:  true,
		Color:  true,
		Styles: NewStyles(&out, true),
	}
	rendered := u.RenderTable(TableSpec{
		Headers: []string{"ID", "STATUS"},
		Rows: [][]string{
			{"bashrc", "[ IN SYNC ]"},
			{"gitconfig", "[ MODIFIED ]"},
		},
		Kinds: map[int][]Kind{1: {KindSuccess, KindWarning}},
	})
	for _, want := range []string{"╭", "│", "╰", "bashrc", "IN SYNC", "MODIFIED", "\x1b["} {
		if !strings.Contains(rendered, want) {
			t.Errorf("fancy table missing %q:\n%s", want, rendered)
		}
	}
	t.Logf("\n%s", rendered)
}

func TestSemanticBadges(t *testing.T) {
	s := NewStyles(&bytes.Buffer{}, false)
	if got := s.Badge(KindSuccess, BadgeLabel("IN SYNC")); got != "[ IN SYNC ]" {
		t.Fatalf("plain badge = %q", got)
	}
}

func TestSpinnerPlainRunsWorkAndReturnsError(t *testing.T) {
	var out bytes.Buffer
	u := New(&out, &out, strings.NewReader(""), false)
	called := false
	boom := errors.New("boom")
	err := u.Spinner(context.Background(), "working...", func(context.Context) error {
		called = true
		return boom
	})
	if !called {
		t.Fatal("plain spinner did not run the work function")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("spinner error = %v, want boom", err)
	}
	if out.Len() != 0 {
		t.Fatalf("plain spinner wrote output: %q", out.String())
	}
}
