// Package path provides dotctl's typed path model.
//
// All paths inside dotctl are stored in a normalized "internal" form:
//
//   - absolute
//   - forward slashes only
//   - cleaned (no "." or ".." components)
//   - on Windows, the volume letter is upper-cased ("C:/Users/me")
//   - on Windows, UNC paths keep the "//server/share" root
//
// The three types (AbsPath, RelPath, ExtPath) exist to make the common path
// bugs unrepresentable: joining two absolute paths, comparing paths without
// case folding on Windows, or passing untrusted user input straight to a
// syscall.
package path

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// Sep is the internal path separator. It is never os-specific.
const Sep = '/'

var (
	// ErrNotAbsolute is returned when a path that must be absolute is not.
	ErrNotAbsolute = errors.New("path is not absolute")
	// ErrEmpty is returned for empty path input.
	ErrEmpty = errors.New("path is empty")
	// ErrEscape is returned when a relative path escapes its root.
	ErrEscape = errors.New("path escapes its root")
)

// AbsPath is an absolute, cleaned path in internal form.
type AbsPath string

// RelPath is a path relative to some root. It never starts with a separator
// and never contains ".." components that would escape the root.
type RelPath string

// ExtPath is untrusted external path input: "~/x", "%APPDATA%\\x", "./y".
type ExtPath string

// String returns the internal representation.
func (a AbsPath) String() string { return string(a) }

// GoString makes %#v readable in test failures.
func (a AbsPath) GoString() string { return "AbsPath(" + string(a) + ")" }

// IsAbs reports whether the path is absolute in internal form.
func (a AbsPath) IsAbs() bool { return isAbs(string(a)) }

// Dir returns the parent directory of a.
func (a AbsPath) Dir() AbsPath {
	s := string(a)
	root, rest := splitRoot(s)
	_ = root
	if i := strings.LastIndexByte(rest, Sep); i >= 0 {
		return AbsPath(cleanAbs(s[:len(s)-len(rest)+i]))
	}
	return AbsPath(cleanAbs(s))
}

// Base returns the final element of the path.
func (a AbsPath) Base() string {
	s := strings.TrimSuffix(string(a), "/")
	if i := strings.LastIndexByte(s, Sep); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Ext returns the final extension including the dot, or "".
func (a AbsPath) Ext() string {
	base := a.Base()
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return base[i:]
	}
	return ""
}

// Join appends a relative path to a.
func (a AbsPath) Join(rel RelPath) AbsPath {
	base := strings.TrimSuffix(string(a), "/")
	if base == "" {
		return AbsPath(cleanAbs("/" + string(rel)))
	}
	return AbsPath(cleanAbs(base + "/" + string(rel)))
}

// RelTo returns the relative path from base to a. Both must share a volume.
func (a AbsPath) RelTo(base AbsPath) (RelPath, error) {
	av, ar := splitRoot(string(a))
	bv, br := splitRoot(string(base))
	if av != bv {
		return "", fmt.Errorf("path: %q and %q are on different volumes", a, base)
	}
	ac := splitComponents(ar)
	bc := splitComponents(br)
	i := 0
	for i < len(ac) && i < len(bc) && ac[i] == bc[i] {
		i++
	}
	out := make([]string, 0, len(ac)-i+2)
	for range bc[i:] {
		out = append(out, "..")
	}
	out = append(out, ac[i:]...)
	if len(out) == 0 {
		return ".", nil
	}
	return RelPath(strings.Join(out, string(Sep))), nil
}

// Equal reports path equality using platform comparison rules.
func (a AbsPath) Equal(b AbsPath) bool { return a.Key() == b.Key() }

// ValidRel reports whether r is a clean, non-escaping relative path.
func (r RelPath) Valid() bool {
	s := string(r)
	if s == "" || s == "." || strings.HasPrefix(s, "/") {
		return false
	}
	if isAbs(s) {
		return false
	}
	depth := 0
	for _, c := range strings.Split(s, string(Sep)) {
		switch c {
		case "", ".":
			return false
		case "..":
			depth--
			if depth < 0 {
				return false
			}
		default:
			depth++
		}
	}
	return true
}

// Join appends another relative path.
func (r RelPath) Join(other RelPath) RelPath {
	if string(r) == "" {
		return other
	}
	return RelPath(string(r) + "/" + string(other))
}

// String returns the internal form.
func (r RelPath) String() string { return string(r) }

// String returns the raw (unexpanded) form.
func (e ExtPath) String() string { return string(e) }

func isAbs(s string) bool {
	if strings.HasPrefix(s, "/") {
		if runtime.GOOS == "windows" {
			// A single leading slash on Windows is root-relative without a
			// volume; only UNC paths ("//server/share") are absolute.
			return strings.HasPrefix(s, "//")
		}
		return true
	}
	if runtime.GOOS == "windows" && len(s) >= 3 && s[2] == '/' && s[1] == ':' {
		return isDriveLetter(s[0])
	}
	return false
}

func isDriveLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// splitRoot separates the volume/root prefix from the remainder. The returned
// rest always carries its leading separator when there is one.
func splitRoot(s string) (root, rest string) {
	if strings.HasPrefix(s, "//") {
		t := s[2:]
		i := strings.IndexByte(t, Sep)
		if i < 0 {
			return "//" + t, "/"
		}
		server := t[:i]
		u := t[i+1:]
		j := strings.IndexByte(u, Sep)
		share := u
		r := ""
		if j >= 0 {
			share = u[:j]
			r = u[j:]
		}
		return "//" + server + "/" + share, r
	}
	if runtime.GOOS == "windows" && len(s) >= 2 && s[1] == ':' && isDriveLetter(s[0]) {
		return strings.ToUpper(s[:1]) + ":", s[2:]
	}
	return "", s
}

func splitComponents(s string) []string {
	parts := strings.Split(s, string(Sep))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		out = append(out, p)
	}
	return out
}

// cleanAbs normalizes an absolute path in internal form.
func cleanAbs(s string) string {
	root, rest := splitRoot(s)
	components := splitComponents(rest)
	out := make([]string, 0, len(components))
	for _, c := range components {
		if c == ".." {
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, c)
	}
	joined := strings.Join(out, string(Sep))
	if root != "" {
		if joined == "" {
			return root + "/"
		}
		return root + "/" + joined
	}
	return "/" + joined
}
