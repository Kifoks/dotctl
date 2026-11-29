// Package tui contains dotctl's terminal presentation layer: semantic colors,
// icons, tables, spinners, and interactive prompts. Nothing here contains
// domain logic; commands pass plain data in and receive rendered strings.
package tui

import (
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Kind is a semantic intent used to pick a color and icon.
type Kind int

// Semantic kinds used across the CLI.
const (
	KindMuted Kind = iota
	KindSuccess
	KindWarning
	KindError
	KindInfo
	KindAccent
)

// Icons used by the styled renderer. Plain output never prints them, so
// scripts and files that receive piped output stay ASCII-clean.
const (
	IconSuccess = "✓"
	IconError   = "✗"
	IconWarning = "⚠"
	IconInfo    = "ℹ"
	IconArrow   = "→"
	IconBullet  = "•"
	IconSpark   = "✦"
)

// Palette is dotctl's semantic color palette. The values are bright enough
// for both light and dark terminals and intentionally distinct.
const (
	colorSuccess = lipgloss.Color("#22C55E")
	colorWarning = lipgloss.Color("#EAB308")
	colorError   = lipgloss.Color("#EF4444")
	colorInfo    = lipgloss.Color("#06B6D4")
	colorMuted   = lipgloss.Color("#6B7280")
	colorAccent  = lipgloss.Color("#8B5CF6")
	colorText    = lipgloss.Color("#E5E7EB")
)

// Styles renders semantic text. A zero-value-ish Styles with Enabled()==false
// returns text unchanged, which is what --no-color, --json, and piped output
// use.
type Styles struct {
	enabled  bool
	renderer *lipgloss.Renderer

	green  lipgloss.Style
	red    lipgloss.Style
	yellow lipgloss.Style
	cyan   lipgloss.Style
	muted  lipgloss.Style
	accent lipgloss.Style
	text   lipgloss.Style
	bold   lipgloss.Style

	title      lipgloss.Style
	tableHead  lipgloss.Style
	tableCell  lipgloss.Style
	tableBadge lipgloss.Style
	border     lipgloss.Style
}

// NewStyles builds a style set that writes color escapes appropriate for w.
// When enabled is false every render method returns its input unchanged.
func NewStyles(w io.Writer, enabled bool) *Styles {
	r := lipgloss.NewRenderer(w)
	if enabled {
		r.SetColorProfile(termenv.TrueColor)
	} else {
		r.SetColorProfile(termenv.Ascii)
	}
	s := &Styles{enabled: enabled, renderer: r}
	s.green = r.NewStyle().Foreground(colorSuccess)
	s.red = r.NewStyle().Foreground(colorError)
	s.yellow = r.NewStyle().Foreground(colorWarning)
	s.cyan = r.NewStyle().Foreground(colorInfo)
	s.muted = r.NewStyle().Foreground(colorMuted)
	s.accent = r.NewStyle().Foreground(colorAccent)
	s.text = r.NewStyle().Foreground(colorText)
	s.bold = r.NewStyle().Bold(true)
	s.title = r.NewStyle().Bold(true).Foreground(colorAccent)
	s.tableHead = r.NewStyle().Bold(true).Foreground(colorAccent).Padding(0, 1)
	s.tableCell = r.NewStyle().Foreground(colorText).Padding(0, 1)
	s.tableBadge = r.NewStyle().Bold(true).Padding(0, 1)
	s.border = r.NewStyle().Foreground(colorMuted)
	return s
}

// Enabled reports whether colors and glyph decoration are active.
func (s *Styles) Enabled() bool { return s != nil && s.enabled }

// Renderer exposes the underlying lipgloss renderer for table construction.
func (s *Styles) Renderer() *lipgloss.Renderer { return s.renderer }

func paint(style lipgloss.Style, s string) string { return style.Render(s) }

// Green renders success text.
func (s *Styles) Green(text string) string { return paint(s.green, text) }

// Red renders error or deletion text.
func (s *Styles) Red(text string) string { return paint(s.red, text) }

// Yellow renders warning text.
func (s *Styles) Yellow(text string) string { return paint(s.yellow, text) }

// Cyan renders informational text.
func (s *Styles) Cyan(text string) string { return paint(s.cyan, text) }

// Muted renders secondary text.
func (s *Styles) Muted(text string) string { return paint(s.muted, text) }

// Accent renders emphasis text.
func (s *Styles) Accent(text string) string { return paint(s.accent, text) }

// Bold renders bold text.
func (s *Styles) Bold(text string) string { return paint(s.bold, text) }

// Strong renders bold text in the color for kind.
func (s *Styles) Strong(kind Kind, text string) string {
	if !s.Enabled() {
		return text
	}
	return paint(s.styleFor(kind).Bold(true), text)
}

// Path renders a filesystem path in the informational color.
func (s *Styles) Path(text string) string { return s.Cyan(text) }

// Title renders a command or section heading.
func (s *Styles) Title(text string) string { return paint(s.title, text) }

// Paint renders text with the color for kind.
func (s *Styles) Paint(kind Kind, text string) string {
	if !s.Enabled() {
		return text
	}
	return paint(s.styleFor(kind), text)
}

// Badge renders a status badge such as "[ IN SYNC ]" in the color for kind.
func (s *Styles) Badge(kind Kind, label string) string {
	if !s.Enabled() {
		return label
	}
	return paint(s.styleFor(kind), label)
}

// Icon returns the symbol for kind, or "" when styling is disabled.
func (s *Styles) Icon(kind Kind) string {
	if !s.Enabled() {
		return ""
	}
	switch kind {
	case KindSuccess:
		return IconSuccess
	case KindWarning:
		return IconWarning
	case KindError:
		return IconError
	case KindInfo:
		return IconInfo
	case KindAccent:
		return IconSpark
	default:
		return IconBullet
	}
}

// Rule renders a subtle horizontal separator.
func (s *Styles) Rule(width int) string {
	if width <= 0 {
		width = 48
	}
	if !s.Enabled() {
		return strings.Repeat("-", width)
	}
	return s.muted.Render(strings.Repeat("─", width))
}

func (s *Styles) styleFor(kind Kind) lipgloss.Style {
	switch kind {
	case KindSuccess:
		return s.green
	case KindWarning:
		return s.yellow
	case KindError:
		return s.red
	case KindInfo:
		return s.cyan
	case KindAccent:
		return s.accent
	default:
		return s.muted
	}
}
