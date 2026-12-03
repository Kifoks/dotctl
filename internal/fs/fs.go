// Package fs is dotctl's filesystem abstraction.
//
// The interface is deliberately narrow: no file handles, no streaming, no
// io/fs coupling. That is what makes three implementations practical:
//
//   - RealFS: the real operating system.
//   - DryRunFS: a decorator that records every mutation and discards it.
//   - memfs: an in-memory filesystem for unit tests.
//
// All paths are internal absolute paths (see package path). Implementations
// convert to the native form at the syscall boundary.
package fs

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/dotctl/dotctl/internal/path"
)

// Kind is the type of a filesystem entry.
type Kind int

const (
	// KindUnknown is a kind that could not be determined.
	KindUnknown Kind = iota
	// KindDir is a directory.
	KindDir
	// KindFile is a regular file.
	KindFile
	// KindSymlink is a symbolic link.
	KindSymlink
	// KindOther is a device, socket, FIFO, or reparse point.
	KindOther
)

// String implements fmt.Stringer.
func (k Kind) String() string {
	switch k {
	case KindDir:
		return "dir"
	case KindFile:
		return "file"
	case KindSymlink:
		return "symlink"
	case KindOther:
		return "other"
	default:
		return "unknown"
	}
}

// FileInfo describes one filesystem entry.
type FileInfo struct {
	Path    path.AbsPath
	Kind    Kind
	Size    int64
	Mode    os.FileMode
	ModTime time.Time
	// Link is the absolute link target for KindSymlink.
	Link path.AbsPath
}

// DirEntry is one element of a directory listing.
type DirEntry struct {
	Name string
	Path path.AbsPath
	Kind Kind
	Size int64
}

// WalkFunc is called for every entry during a walk. Returning SkipDir on a
// directory skips its contents.
type WalkFunc func(p path.AbsPath, info FileInfo, err error) error

// SkipDir is returned by a WalkFunc to skip the current directory's contents.
//
//nolint:staticcheck // the name deliberately mirrors io/fs.SkipDir.
var SkipDir = errors.New("skip this directory")

// WriteOptions controls a file write.
type WriteOptions struct {
	// Mode is the permission bits to apply. Zero means "keep existing mode,
	// or 0644 for new files".
	Mode os.FileMode
	// Overwrite allows replacing an existing file.
	Overwrite bool
}

// VolumeInfo describes the volume containing a path. It is how dotctl decides
// whether a linking strategy is even possible.
type VolumeInfo struct {
	Root          path.AbsPath
	FSType        string
	CaseSensitive bool
	// MaxPathLen is the effective path limit in characters: 4096 on Linux,
	// 260 or 32767 on Windows.
	MaxPathLen int
	// SymlinkOK reports whether creating symlinks works without elevation.
	SymlinkOK bool
	// JunctionOK reports whether directory junctions can be created (Windows).
	JunctionOK bool
	// HardlinkOK reports whether creating hard links on this volume works.
	HardlinkOK bool
	// LongPaths reports whether the OS-wide long path setting is on (Windows).
	LongPaths bool
}

// Junctioner is implemented by filesystems that can create directory
// junctions (Windows). Callers type-assert; other platforms leave it out.
type Junctioner interface {
	Junction(ctx context.Context, target, link path.AbsPath) error
}

// FS is dotctl's only filesystem surface.
type FS interface {
	Stat(ctx context.Context, p path.AbsPath) (FileInfo, error)
	Lstat(ctx context.Context, p path.AbsPath) (FileInfo, error)
	ReadFile(ctx context.Context, p path.AbsPath) ([]byte, error)
	ReadDir(ctx context.Context, p path.AbsPath) ([]DirEntry, error)
	WalkDir(ctx context.Context, root path.AbsPath, fn WalkFunc) error

	MkdirAll(ctx context.Context, p path.AbsPath, mode os.FileMode) error
	WriteFile(ctx context.Context, p path.AbsPath, data []byte, opts WriteOptions) error
	Remove(ctx context.Context, p path.AbsPath) error
	RemoveAll(ctx context.Context, p path.AbsPath) error
	Rename(ctx context.Context, oldp, newp path.AbsPath) error
	Chmod(ctx context.Context, p path.AbsPath, mode os.FileMode) error

	Symlink(ctx context.Context, oldp, newp path.AbsPath) error
	Readlink(ctx context.Context, p path.AbsPath) (path.AbsPath, error)
	Link(ctx context.Context, oldp, newp path.AbsPath) error

	VolumeInfo(ctx context.Context, p path.AbsPath) (VolumeInfo, error)
	Home(ctx context.Context) (path.AbsPath, error)
}

// Exists reports whether p exists. Permission errors are returned, not
// swallowed.
func Exists(ctx context.Context, f FS, p path.AbsPath) (bool, error) {
	_, err := f.Lstat(ctx, p)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// ReadFileIfExists reads p, returning (nil, false, nil) when it is absent.
func ReadFileIfExists(ctx context.Context, f FS, p path.AbsPath) ([]byte, bool, error) {
	b, err := f.ReadFile(ctx, p)
	if err == nil {
		return b, true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return nil, false, err
}

// ReadAll is a small io helper kept here so callers do not import io.
func ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }

// Walk walks f from root using ReadDir and Lstat. It is the shared
// implementation used by memfs and DryRunFS.
func Walk(ctx context.Context, f FS, root path.AbsPath, fn WalkFunc) error {
	return walkGeneric(ctx, f, root, fn)
}

// walkGeneric implements WalkDir in terms of ReadDir and Stat. memfs and
// DryRunFS use it so their behavior matches exactly.
func walkGeneric(ctx context.Context, f FS, root path.AbsPath, fn WalkFunc) error {
	info, err := f.Lstat(ctx, root)
	if err != nil {
		return fn(root, FileInfo{Path: root}, err)
	}
	return walkInto(ctx, f, root, info, fn)
}

func walkInto(ctx context.Context, f FS, p path.AbsPath, info FileInfo, fn WalkFunc) error {
	if err := fn(p, info, nil); err != nil {
		if errors.Is(err, SkipDir) && info.Kind == KindDir {
			return nil
		}
		return err
	}
	if info.Kind != KindDir {
		return nil
	}
	entries, err := f.ReadDir(ctx, p)
	if err != nil {
		return fn(p, info, err)
	}
	for _, e := range entries {
		child, err := f.Lstat(ctx, e.Path)
		if err != nil {
			if fnErr := fn(e.Path, FileInfo{Path: e.Path}, err); fnErr != nil {
				return fnErr
			}
			continue
		}
		if err := walkInto(ctx, f, e.Path, child, fn); err != nil {
			return err
		}
	}
	return nil
}
