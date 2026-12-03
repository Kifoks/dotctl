package apply

import (
	"fmt"
	"strings"

	"github.com/dotctl/dotctl/internal/path"
)

// FileDiff is one entry's preview.
type FileDiff struct {
	EntryID string
	Target  path.AbsPath
	// Kind is "create", "update", "mode", "link", "remove", "skip", or
	// "conflict".
	Kind   string
	Binary bool
	// Unified is the unified diff text for text files.
	Unified string
	// Note carries a human-readable explanation (mode change, link target,
	// skip reason).
	Note string
}

// DiffSet is the full preview.
type DiffSet struct {
	Files []FileDiff
}

// Empty reports whether nothing would change.
func (d *DiffSet) Empty() bool { return d == nil || len(d.Files) == 0 }

// DiffStyle controls how a DiffSet is rendered. A nil field means "print the
// text unchanged", so the zero value produces the same plain unified diff as
// before. The CLI supplies lipgloss-backed functions; this package stays free
// of presentation dependencies.
type DiffStyle struct {
	// Header renders a file-level heading. When nil, no heading is printed
	// and the output remains a plain unified diff.
	Header func(FileDiff) string
	// Added, Removed, Context, and Hunk color a single line (including its
	// trailing newline) of unified diff text.
	Added   func(string) string
	Removed func(string) string
	Context func(string) string
	Hunk    func(string) string
	// Dim renders metadata such as "\ No newline at end of file".
	Dim func(string) string
	// Note renders a human-readable explanation for non-text changes.
	Note func(string) string
}

// Render produces the diff preview using the supplied style.
func (d *DiffSet) Render(st DiffStyle) string {
	if d.Empty() {
		return ""
	}
	var b strings.Builder
	for _, f := range d.Files {
		if st.Header != nil {
			b.WriteString(st.Header(f))
			b.WriteString("\n")
		}
		switch {
		case f.Unified != "":
			b.WriteString(ColorizeUnified(f.Unified, st))
		case f.Note != "":
			line := fmt.Sprintf("%s: %s: %s", f.Kind, f.Target, f.Note)
			if st.Header != nil {
				line = "  " + f.Note
			}
			b.WriteString(applyStyle(st.Note, line))
			b.WriteString("\n")
		default:
			line := fmt.Sprintf("%s: %s", f.Kind, f.Target)
			if st.Header != nil {
				line = "  " + f.Target.String()
			}
			b.WriteString(applyStyle(st.Note, line))
			b.WriteString("\n")
		}
		if st.Header != nil {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// ColorizeUnified styles the lines of a unified diff according to prefix. It
// leaves the text byte-for-byte intact apart from added ANSI sequences.
func ColorizeUnified(text string, st DiffStyle) string {
	if st.Added == nil && st.Removed == nil && st.Context == nil && st.Hunk == nil && st.Dim == nil {
		return text
	}
	var b strings.Builder
	for _, line := range splitLines(text) {
		body, newline := trimNewline(line)
		switch {
		case strings.HasPrefix(body, "+++"), strings.HasPrefix(body, "+"):
			b.WriteString(applyStyle(st.Added, body))
		case strings.HasPrefix(body, "---"), strings.HasPrefix(body, "-"):
			b.WriteString(applyStyle(st.Removed, body))
		case strings.HasPrefix(body, "@@"):
			b.WriteString(applyStyle(st.Hunk, body))
		case strings.HasPrefix(body, `\`):
			b.WriteString(applyStyle(st.Dim, body))
		default:
			b.WriteString(applyStyle(st.Context, body))
		}
		b.WriteString(newline)
	}
	return b.String()
}

func applyStyle(fn func(string) string, s string) string {
	if fn == nil {
		return s
	}
	return fn(s)
}

func trimNewline(line string) (body, newline string) {
	switch {
	case strings.HasSuffix(line, "\r\n"):
		return strings.TrimSuffix(line, "\r\n"), "\r\n"
	case strings.HasSuffix(line, "\n"):
		return strings.TrimSuffix(line, "\n"), "\n"
	default:
		return line, ""
	}
}

// String renders the diff set for the terminal in plain unified form.
func (d *DiffSet) String() string { return d.Render(DiffStyle{}) }

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

// UnifiedDiff computes a line-based unified diff. oldName/newName appear in
// the header (typically "a/<target>" and "b/<target>").
func UnifiedDiff(oldName, newName string, old, new []byte) (string, bool) {
	if IsBinary(old) || IsBinary(new) {
		return fmt.Sprintf("Binary files %s and %s differ\n", oldName, newName), true
	}
	oldLines := splitLines(string(old))
	newLines := splitLines(string(new))
	ops := lcsOps(oldLines, newLines)

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldName, newName)

	const contextLines = 3
	type hunk struct {
		oldStart, oldCount int
		newStart, newCount int
		lines              []string
	}
	var hunks []hunk
	type change struct {
		oldIndex, newIndex int
		op                 diffOp
	}
	var changes []change
	oi, ni := 0, 0
	for _, op := range ops {
		switch op.kind {
		case ' ':
			oi++
			ni++
		case '-':
			changes = append(changes, change{oldIndex: oi, newIndex: ni, op: op})
			oi++
		case '+':
			changes = append(changes, change{oldIndex: oi, newIndex: ni, op: op})
			ni++
		}
	}
	// Group changes into hunks separated by more than 2*context equal lines.
	i := 0
	for i < len(changes) {
		start := i
		end := i
		for end+1 < len(changes) {
			gapOld := changes[end+1].oldIndex - changes[end].oldIndex
			gapNew := changes[end+1].newIndex - changes[end].newIndex
			if gapOld > 2*contextLines || gapNew > 2*contextLines {
				break
			}
			end++
		}
		first := changes[start]
		last := changes[end]
		oldStart := first.oldIndex - contextLines
		if oldStart < 0 {
			oldStart = 0
		}
		newStart := first.newIndex - contextLines
		if newStart < 0 {
			newStart = 0
		}
		oldEnd := last.oldIndex + contextLines + 1
		if oldEnd > len(oldLines) {
			oldEnd = len(oldLines)
		}
		newEnd := last.newIndex + contextLines + 1
		if newEnd > len(newLines) {
			newEnd = len(newLines)
		}
		h := hunk{oldStart: oldStart + 1, newStart: newStart + 1}
		// Walk the region, emitting context and changes.
		oi = oldStart
		ni = newStart
		ci := start
		for oi < oldEnd || ni < newEnd {
			if ci <= end && changes[ci].oldIndex == oi && changes[ci].newIndex == ni {
				op := changes[ci].op
				h.lines = append(h.lines, string(op.kind)+op.line)
				if op.kind == '-' {
					h.oldCount++
					oi++
				} else {
					h.newCount++
					ni++
				}
				ci++
				continue
			}
			if oi < oldEnd {
				h.lines = append(h.lines, " "+oldLines[oi])
				h.oldCount++
				h.newCount++
				oi++
				ni++
				continue
			}
			break
		}
		hunks = append(hunks, h)
		i = end + 1
	}
	for _, h := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.oldStart, h.oldCount, h.newStart, h.newCount)
		for _, line := range h.lines {
			b.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return b.String(), false
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// lcsOps computes a shortest edit script using an LCS table. It falls back to
// a whole-file replace for very large inputs to bound memory.
func lcsOps(a, b []string) []diffOp {
	const maxCells = 4_000_000
	if len(a)*len(b) > maxCells {
		ops := make([]diffOp, 0, len(a)+len(b))
		for _, l := range a {
			ops = append(ops, diffOp{kind: '-', line: l})
		}
		for _, l := range b {
			ops = append(ops, diffOp{kind: '+', line: l})
		}
		return ops
	}
	n, m := len(a), len(b)
	table := make([][]int32, n+1)
	for i := range table {
		table[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else if table[i+1][j] >= table[i][j+1] {
				table[i][j] = table[i+1][j]
			} else {
				table[i][j] = table[i][j+1]
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffOp{kind: ' ', line: a[i]})
			i++
			j++
		case table[i+1][j] >= table[i][j+1]:
			ops = append(ops, diffOp{kind: '-', line: a[i]})
			i++
		default:
			ops = append(ops, diffOp{kind: '+', line: b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{kind: '-', line: a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{kind: '+', line: b[j]})
	}
	return ops
}
