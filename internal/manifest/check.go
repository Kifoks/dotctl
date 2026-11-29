package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	petoml "github.com/pelletier/go-toml/v2"

	"github.com/dotctl/dotctl/internal/path"
)

// Issue is one manifest validation problem. Line is 1-based and 0 when the
// problem cannot be tied to a source line.
type Issue struct {
	Line    int
	Column  int
	Field   string
	Message string
}

// String renders the issue in the form "field: message".
func (i Issue) String() string {
	if i.Field == "" {
		return i.Message
	}
	return i.Field + ": " + i.Message
}

// Check parses and validates manifest bytes, reporting every problem it can
// find instead of stopping at the first one. It is the implementation behind
// `dotctl validate`; `Parse` stays fail-fast for normal command loading.
//
// A TOML syntax error prevents semantic validation, because there is no
// reliable document to check; all other problems are reported together.
func Check(data []byte) []Issue {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	lines := strings.Split(string(data), "\n")

	m, err := Decode(data)
	if err != nil {
		issue := Issue{Message: "TOML syntax error: " + err.Error()}
		var de *petoml.DecodeError
		if errors.As(err, &de) {
			issue.Line, issue.Column = de.Position()
			// Error() is the terse form; the decoder's human form repeats the
			// source line, which the caller already prints.
			issue.Message = "TOML syntax error: " + de.Error()
		}
		return []Issue{issue}
	}

	var issues []Issue

	switch {
	case m.Schema == 0:
		issues = append(issues, Issue{
			Line: lineOf(lines, "schema ="), Field: "schema",
			Message: fmt.Sprintf("missing schema declaration (expected schema = %d)", SchemaVersion),
		})
	case m.Schema > SchemaVersion:
		issues = append(issues, Issue{
			Line: lineOf(lines, "schema ="), Field: "schema",
			Message: fmt.Sprintf("schema %d is newer than this dotctl supports (%d); upgrade dotctl", m.Schema, SchemaVersion),
		})
	case m.Schema < SchemaVersion:
		issues = append(issues, Issue{
			Line: lineOf(lines, "schema ="), Field: "schema",
			Message: fmt.Sprintf("schema %d is too old; run `dotctl manifest migrate` (not yet implemented)", m.Schema),
		})
	}

	for _, err := range flatten(m.Validate()) {
		issues = append(issues, issueFor(err, lines))
	}

	// Validate skips the default-profile check when no [profiles] table
	// exists. Resolve still rejects a non-default name there, so Check reports
	// it too.
	if m.DefaultProfile != "" && len(m.Profiles) == 0 && m.DefaultProfile != "personal" {
		issues = append(issues, Issue{
			Line: lineOf(lines, "default_profile"), Field: "default_profile",
			Message: fmt.Sprintf("%q does not exist and the manifest defines no [profiles]", m.DefaultProfile),
		})
	}

	// Validate only checks structure. These checks need the source field
	// itself and are cheap enough to include in the same pass.
	for i, d := range m.Dotfiles {
		where := fmt.Sprintf("dotfiles[%d]", i)
		for _, src := range sourcesOf(d) {
			if strings.TrimSpace(src) == "" {
				continue // reported as an empty source already
			}
			rel := path.RelPath(strings.ReplaceAll(src, `\`, "/"))
			if !rel.Valid() {
				issues = append(issues, Issue{
					Line: lineOfEntry(lines, "dotfiles", i), Field: where + ".source",
					Message: fmt.Sprintf("source %q must be a relative path inside the repo (no absolute path, no ..)", src),
				})
			}
		}
	}
	return issues
}

// issueFor turns one Validate error into an Issue, recovering the field name
// and the best-effort source line from its message.
func issueFor(err error, lines []string) Issue {
	msg := err.Error()
	field := ""
	if i := strings.Index(msg, ":"); i > 0 {
		candidate := msg[:i]
		if strings.Contains(candidate, ".") || strings.Contains(candidate, "[") {
			field = candidate
			msg = strings.TrimSpace(msg[i+1:])
		}
	}
	return Issue{
		Line:    lineOfField(lines, field),
		Field:   field,
		Message: msg,
	}
}

// flatten expands errors.Join trees into their leaves.
func flatten(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range joined.Unwrap() {
			out = append(out, flatten(e)...)
		}
		return out
	}
	return []error{err}
}

// lineOfField finds a plausible line for a dotted field path. TOML has no
// retained positions in the decoded struct, so the lookup is textual and
// deliberately conservative: no match means line 0.
func lineOfField(lines []string, field string) int {
	if field == "" {
		return 0
	}
	switch {
	case strings.HasPrefix(field, "dotfiles["):
		return lineOfEntry(lines, "dotfiles", indexOf(field, "dotfiles"))
	case strings.HasPrefix(field, "scripts["):
		return lineOfEntry(lines, "scripts", indexOf(field, "scripts"))
	case strings.HasPrefix(field, "profiles."):
		name := strings.TrimPrefix(field, "profiles.")
		if i := strings.IndexAny(name, ".["); i >= 0 {
			name = name[:i]
		}
		return lineOfSection(lines, "[profiles."+name+"]")
	case strings.HasPrefix(field, "packages."):
		rest := strings.TrimPrefix(field, "packages.")
		if i := strings.IndexAny(rest, ".["); i >= 0 {
			rest = rest[:i]
		}
		return lineOfSection(lines, "[packages."+rest+"]")
	case strings.HasPrefix(field, "secrets"):
		return lineOfSection(lines, "[secrets]")
	case field == "schema", field == "default_profile":
		return lineOf(lines, field)
	case strings.HasPrefix(field, "settings."):
		return lineOf(lines, strings.TrimPrefix(field, "settings.")+" =")
	}
	return 0
}

// lineOfEntry returns the line of the n-th (0-based) "[[" table header.
func lineOfEntry(lines []string, table string, n int) int {
	if n < 0 {
		return 0
	}
	header := "[[" + table + "]]"
	seen := 0
	for i, line := range lines {
		if strings.TrimSpace(line) == header {
			if seen == n {
				return i + 1
			}
			seen++
		}
	}
	return 0
}

// lineOfSection returns the line of a [table] header.
func lineOfSection(lines []string, header string) int {
	for i, line := range lines {
		if strings.TrimSpace(line) == header {
			return i + 1
		}
	}
	return 0
}

// lineOf returns the first line containing needle.
func lineOf(lines []string, needle string) int {
	for i, line := range lines {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	return 0
}

// indexOf extracts n from "prefix[n]".
func indexOf(field, prefix string) int {
	start := strings.Index(field, prefix+"[")
	if start < 0 {
		return -1
	}
	rest := field[start+len(prefix)+1:]
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return -1
	}
	n := 0
	for _, r := range rest[:end] {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// sourcesOf lists the base and per-OS sources of one entry.
func sourcesOf(d Dotfile) []string {
	out := []string{d.Source}
	if d.Linux != nil && d.Linux.Source != "" {
		out = append(out, d.Linux.Source)
	}
	if d.Windows != nil && d.Windows.Source != "" {
		out = append(out, d.Windows.Source)
	}
	return out
}
