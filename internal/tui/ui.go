package tui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// UI is dotctl's human-facing terminal interface. It degrades to plain text
// whenever the output is not a terminal, --no-color is set, or --json is used.
type UI struct {
	Out         io.Writer
	Err         io.Writer
	In          io.Reader
	Color       bool
	Fancy       bool
	Interactive bool
	Width       int
	Styles      *Styles
}

// New builds a UI for the given streams. plain forces plain output (used for
// --no-color and --json); otherwise the terminal is probed with isatty.
func New(out, errOut io.Writer, in io.Reader, plain bool) *UI {
	noColorEnv := os.Getenv("NO_COLOR") != ""
	fancy := !plain && !noColorEnv && isTerminal(out) && !strings.EqualFold(os.Getenv("TERM"), "dumb")
	color := fancy
	if plain {
		color = false
	}
	u := &UI{
		Out:         out,
		Err:         errOut,
		In:          in,
		Color:       color,
		Fancy:       fancy,
		Interactive: fancy && isTerminalReader(in),
		Styles:      NewStyles(out, color),
	}
	if fancy {
		u.Width = terminalWidth(out)
	}
	return u
}

// Plain reports whether decoration is disabled.
func (u *UI) Plain() bool { return u == nil || !u.Styles.Enabled() }

// IsTerminal reports whether w is an interactive terminal.
func IsTerminal(w io.Writer) bool { return isTerminal(w) }

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func isTerminalReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func terminalWidth(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return 0
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil || width <= 0 {
		return 0
	}
	return width
}

// Success prints a green status line, e.g. "✓ Already up to date."
func (u *UI) Success(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u.Plain() {
		_, _ = fmt.Fprintln(u.Out, message)
		return
	}
	_, _ = fmt.Fprintf(u.Out, "%s %s\n", u.Styles.Paint(KindSuccess, IconSuccess), u.Styles.Green(message))
}

// Info prints a cyan informational line.
func (u *UI) Info(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u.Plain() {
		_, _ = fmt.Fprintln(u.Out, message)
		return
	}
	_, _ = fmt.Fprintf(u.Out, "%s %s\n", u.Styles.Paint(KindInfo, IconArrow), u.Styles.Cyan(message))
}

// Warn prints a yellow warning to stderr.
func (u *UI) Warn(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u.Plain() {
		_, _ = fmt.Fprintf(u.Err, "warning: %s\n", message)
		return
	}
	_, _ = fmt.Fprintf(u.Err, "%s %s\n", u.Styles.Paint(KindWarning, IconWarning), u.Styles.Yellow(message))
}

// Error prints a red error to stderr.
func (u *UI) Error(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u.Plain() {
		_, _ = fmt.Fprintf(u.Err, "error: %s\n", message)
		return
	}
	_, _ = fmt.Fprintf(u.Err, "%s %s\n", u.Styles.Paint(KindError, IconError), u.Styles.Red(message))
}

// Detail prints an indented secondary line.
func (u *UI) Detail(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if u.Plain() {
		_, _ = fmt.Fprintf(u.Out, "  %s\n", message)
		return
	}
	_, _ = fmt.Fprintf(u.Out, "  %s\n", u.Styles.Muted(message))
}

// StatusLine renders one labelled status line. Plain output keeps the classic
// "label detail" form so existing scripts keep working.
func (u *UI) StatusLine(kind Kind, label, detail string) string {
	if u.Plain() {
		if detail == "" {
			return label + "\n"
		}
		return label + " " + detail + "\n"
	}
	icon := u.Styles.Paint(kind, u.Styles.Icon(kind))
	if detail == "" {
		return fmt.Sprintf("%s %s\n", icon, u.Styles.Paint(kind, label))
	}
	return fmt.Sprintf("%s %s %s\n", icon, u.Styles.Paint(kind, label), detail)
}

// Title prints a command heading followed by a separator.
func (u *UI) Title(text string) {
	if u.Plain() {
		_, _ = fmt.Fprintln(u.Out, text)
		return
	}
	_, _ = fmt.Fprintln(u.Out, u.Styles.Title(text))
	_, _ = fmt.Fprintln(u.Out, u.Styles.Rule(len([]rune(text))))
}
