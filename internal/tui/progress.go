package tui

import (
	"fmt"
	"io"
	"strings"
)

// barWidth bounds the rendered bar so a narrow terminal still shows the item
// label. The bar is drawn by hand rather than by pulling in another
// dependency: dotctl's dependency budget is deliberately small, and a bar is
// twenty lines of layout.
const (
	barMinWidth  = 10
	barMaxWidth  = 32
	barFillRune  = '█'
	barEmptyRune = '░'
)

// Progress is a single-line progress indicator for long-running work. It is a
// no-op when the output is not an interactive terminal, when --quiet is set,
// or when --json is used; callers do not have to branch.
type Progress struct {
	out    io.Writer
	styles *Styles
	label  string
	total  int
	width  int

	current int
	enabled bool
	started bool
}

// NewProgress returns a progress indicator. It prints nothing unless stdout is
// an interactive terminal.
func (u *UI) NewProgress(label string, total int) *Progress {
	p := &Progress{label: label, total: total}
	if u == nil || u.Out == nil || !u.Fancy {
		return p
	}
	p.out = u.Out
	p.styles = u.Styles
	p.width = u.Width
	p.enabled = true
	return p
}

// Enabled reports whether the indicator will print anything.
func (p *Progress) Enabled() bool { return p != nil && p.enabled }

// Update redraws the bar for the given position and current item. Update is
// cheap and may be called from a loop.
func (p *Progress) Update(current int, item string) {
	if !p.Enabled() {
		return
	}
	p.current = current
	line := p.render(item)
	// Clear the previous, possibly longer, line before drawing.
	_, _ = fmt.Fprintf(p.out, "\r%s\r%s", strings.Repeat(" ", p.lastWidth()), line)
	p.started = true
}

// Finish prints the completed bar (when one was drawn) and a newline so
// subsequent output starts on a fresh line.
func (p *Progress) Finish() {
	if !p.Enabled() || !p.started {
		return
	}
	_, _ = fmt.Fprintf(p.out, "\r%s\r%s\n", strings.Repeat(" ", p.lastWidth()), p.render(""))
}

// lastWidth bounds the clear-line padding. A rough terminal width is enough;
// over-clearing would wrap.
func (p *Progress) lastWidth() int {
	if p.width <= 1 {
		return 0
	}
	return p.width - 1
}

func (p *Progress) render(item string) string {
	var b strings.Builder
	if p.styles != nil && p.styles.Enabled() {
		b.WriteString(p.styles.Paint(KindAccent, p.label))
	} else {
		b.WriteString(p.label)
	}
	b.WriteString(" ")

	position := ""
	if p.total > 0 {
		filled, empty := p.barCells()
		bar := strings.Repeat(string(barFillRune), filled) + strings.Repeat(string(barEmptyRune), empty)
		if p.styles != nil && p.styles.Enabled() {
			bar = p.styles.Paint(KindSuccess, strings.Repeat(string(barFillRune), filled)) +
				p.styles.Paint(KindMuted, strings.Repeat(string(barEmptyRune), empty))
		}
		b.WriteString(bar)
		position = fmt.Sprintf(" %d/%d", p.current, p.total)
	} else {
		ellipsis := "…"
		if p.styles != nil && p.styles.Enabled() {
			ellipsis = p.styles.Paint(KindInfo, ellipsis)
		}
		position = " " + ellipsis
	}
	b.WriteString(position)

	if item != "" {
		b.WriteString(" ")
		if p.styles != nil && p.styles.Enabled() {
			b.WriteString(p.styles.Muted(item))
		} else {
			b.WriteString(item)
		}
	}
	return b.String()
}

// barCells returns the filled and empty cell counts for the current position.
func (p *Progress) barCells() (filled, empty int) {
	width := barMaxWidth
	if p.width > 0 {
		// Leave room for the label, counters, and the current item.
		available := p.width - len(p.label) - 24
		if available < barMinWidth {
			available = barMinWidth
		}
		width = available
		if width > barMaxWidth {
			width = barMaxWidth
		}
	}
	if p.total <= 0 {
		return 0, width
	}
	ratio := float64(p.current) / float64(p.total)
	if ratio > 1 {
		ratio = 1
	}
	if ratio < 0 {
		ratio = 0
	}
	filled = int(ratio * float64(width))
	if filled > width {
		filled = width
	}
	return filled, width - filled
}
