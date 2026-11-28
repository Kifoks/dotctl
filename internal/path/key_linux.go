//go:build linux

package path

// Key returns the platform comparison key. Linux is case-sensitive, so the
// normalized path is already its own key.
func (a AbsPath) Key() string { return string(a) }

// Native returns the OS-native form for syscalls.
func (a AbsPath) Native() string { return string(a) }

// Extended returns a form usable for paths beyond legacy limits. Linux has no
// such limit, so this is the native form.
func (a AbsPath) Extended() string { return string(a) }

// needsExtended reports whether the path exceeds conservative limits.
func needsExtended(a AbsPath) bool { return false }
