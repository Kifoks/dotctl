//go:build windows

package path

import "strings"

// Key returns the platform comparison key. Windows is case-insensitive and
// case-preserving, so comparisons fold case. Volume letters are upper-cased by
// cleanAbs.
func (a AbsPath) Key() string { return strings.ToLower(string(a)) }

// Native returns the OS-native form for syscalls.
func (a AbsPath) Native() string {
	s := string(a)
	if s == "" {
		return s
	}
	return strings.ReplaceAll(s, "/", `\`)
}

// longPathThreshold is the length above which dotctl switches to the extended
// (\\?\) form. It is deliberately below 260 to leave room for join suffixes.
const longPathThreshold = 240

// Extended returns a form usable for paths beyond MAX_PATH. The extended form
// works whether or not the system-wide long path setting is enabled.
func (a AbsPath) Extended() string {
	n := a.Native()
	if len(n) < longPathThreshold {
		return n
	}
	if strings.HasPrefix(n, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(n, `\\`)
	}
	return `\\?\` + n
}

func needsExtended(a AbsPath) bool { return len(a.Native()) >= longPathThreshold }
