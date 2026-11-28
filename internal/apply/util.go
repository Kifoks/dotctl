// Package apply turns a resolved manifest into a plan and executes it.
//
// The plan is a pure value: it can be rendered as a diff (dry run) or applied.
// Everything happens through fs.FS, so `--dry-run` is the same code path with
// a DryRunFS.
package apply

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// Hash returns the hex SHA-256 of b.
func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// FileHash hashes a file, reporting false when it does not exist.
func FileHash(ctx context.Context, f fs.FS, p path.AbsPath) (string, bool, error) {
	data, ok, err := fs.ReadFileIfExists(ctx, f, p)
	if err != nil || !ok {
		return "", false, err
	}
	return Hash(data), true, nil
}

// NormalizeNewline rewrites line endings. "preserve" is a no-op.
func NormalizeNewline(data []byte, mode string) []byte {
	switch mode {
	case "lf":
		return []byte(strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n"))
	case "crlf":
		s := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
		return []byte(strings.ReplaceAll(s, "\n", "\r\n"))
	default:
		return data
	}
}

// IsBinary reports whether data looks binary (NUL byte in the first 8 KiB).
func IsBinary(data []byte) bool {
	n := len(data)
	if n > 8192 {
		n = 8192
	}
	for i := 0; i < n; i++ {
		if data[i] == 0 {
			return true
		}
	}
	return false
}

// errMissingSource is returned when a template or source file is absent.
var errMissingSource = errors.New("source file missing")

// osFileMode formats a mode as "0644".
func osFileMode(m os.FileMode) string {
	return "0" + strconvOctal(uint32(m.Perm()))
}

func strconvOctal(v uint32) string {
	if v == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v&7)
		v >>= 3
	}
	return string(b[i:])
}
