package tui

import (
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
)

// TableSpec describes a data table. Kinds optionally assigns a semantic color
// to each cell of a column, indexed by row.
type TableSpec struct {
	Headers []string
	Rows    [][]string
	Kinds   map[int][]Kind
}

// RenderTable renders a bordered table on a terminal and an aligned,
// border-free table when output is piped.
func (u *UI) RenderTable(spec TableSpec) string {
	if len(spec.Headers) == 0 || len(spec.Rows) == 0 {
		return ""
	}
	if u == nil || !u.Fancy {
		return PlainTable(spec.Headers, spec.Rows)
	}
	t := table.New().
		Border(lipgloss.RoundedBorder()).
		BorderRow(false).
		BorderColumn(false).
		BorderStyle(u.Styles.border).
		Headers(spec.Headers...).
		Rows(spec.Rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return u.Styles.tableHead
			}
			if kinds, ok := spec.Kinds[col]; ok && row >= 0 && row < len(kinds) {
				style := u.Styles.styleFor(kinds[row])
				return style.Bold(true).Padding(0, 1)
			}
			if col == 0 {
				return u.Styles.tableCell.Bold(true)
			}
			return u.Styles.tableCell
		})
	if u.Width > 0 {
		t = t.Width(u.Width)
	}
	return t.String()
}

// PlainTable aligns columns without borders or color. It is used for piped
// output and as a fallback on terminals that do not support table drawing.
func PlainTable(headers []string, rows [][]string) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	if len(headers) > 0 {
		writeCells(w, headers)
	}
	for _, row := range rows {
		writeCells(w, row)
	}
	_ = w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

func writeCells(w *tabwriter.Writer, cells []string) {
	for i, c := range cells {
		if i > 0 {
			_, _ = w.Write([]byte{'\t'})
		}
		_, _ = w.Write([]byte(c))
	}
	_, _ = w.Write([]byte{'\n'})
}

// BadgeLabel formats a badge cell such as "[ IN SYNC ]".
func BadgeLabel(text string) string { return "[ " + text + " ]" }

// Section renders a small heading suitable for grouping tables.
func (u *UI) Section(title string) string {
	if u == nil || u.Plain() {
		return title + "\n"
	}
	return u.Styles.Bold(u.Styles.Accent(title)) + "\n"
}
