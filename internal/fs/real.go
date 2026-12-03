package fs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dotctl/dotctl/internal/path"
)

// RealFS talks to the actual operating system.
type RealFS struct {
	mu    sync.Mutex
	vols  map[path.AbsPath]VolumeInfo
	home  path.AbsPath
	homeE error
	once  sync.Once
}

// NewReal returns a RealFS.
func NewReal() *RealFS {
	return &RealFS{vols: make(map[path.AbsPath]VolumeInfo)}
}

var _ FS = (*RealFS)(nil)

func (r *RealFS) native(p path.AbsPath) string { return p.Extended() }

// Stat follows symlinks.
func (r *RealFS) Stat(ctx context.Context, p path.AbsPath) (FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return FileInfo{}, err
	}
	st, err := os.Stat(r.native(p))
	if err != nil {
		return FileInfo{Path: p}, err
	}
	return FileInfo{
		Path:    p,
		Kind:    kindOf(st.Mode()),
		Size:    st.Size(),
		Mode:    st.Mode().Perm(),
		ModTime: st.ModTime(),
	}, nil
}

// Lstat does not follow symlinks.
func (r *RealFS) Lstat(ctx context.Context, p path.AbsPath) (FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return FileInfo{}, err
	}
	st, err := os.Lstat(r.native(p))
	if err != nil {
		return FileInfo{Path: p}, err
	}
	info := FileInfo{
		Path:    p,
		Kind:    kindOf(st.Mode()),
		Size:    st.Size(),
		Mode:    st.Mode().Perm(),
		ModTime: st.ModTime(),
	}
	if info.Kind == KindSymlink {
		target, err := r.Readlink(ctx, p)
		if err == nil {
			info.Link = target
		}
	}
	return info, nil
}

// ReadFile reads a regular file.
func (r *RealFS) ReadFile(ctx context.Context, p path.AbsPath) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(r.native(p))
}

// ReadDir lists a directory sorted by name.
func (r *RealFS) ReadDir(ctx context.Context, p path.AbsPath) ([]DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(r.native(p))
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, DirEntry{
			Name: e.Name(),
			Path: p.Join(path.RelPath(e.Name())),
			Kind: kindOf(info.Mode()),
			Size: info.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// WalkDir walks root depth-first in lexical order without following symlinks.
func (r *RealFS) WalkDir(ctx context.Context, root path.AbsPath, fn WalkFunc) error {
	return filepath.WalkDir(r.native(root), func(nativePath string, d os.DirEntry, err error) error {
		p := path.AbsPath(cleanNative(nativePath))
		info := FileInfo{Path: p}
		if err != nil {
			return fn(p, info, err)
		}
		st, ierr := d.Info()
		if ierr != nil {
			return fn(p, info, ierr)
		}
		info.Kind = kindOf(st.Mode())
		info.Size = st.Size()
		info.Mode = st.Mode().Perm()
		info.ModTime = st.ModTime()
		if werr := fn(p, info, nil); werr != nil {
			if errors.Is(werr, SkipDir) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return werr
		}
		return nil
	})
}

// MkdirAll creates p and all parents.
func (r *RealFS) MkdirAll(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o755
	}
	return os.MkdirAll(r.native(p), mode)
}

// WriteFile writes data atomically (temp file + rename in the same directory).
func (r *RealFS) WriteFile(ctx context.Context, p path.AbsPath, data []byte, opts WriteOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	native := r.native(p)
	if !opts.Overwrite {
		if _, err := os.Lstat(native); err == nil {
			return &os.PathError{Op: "write", Path: native, Err: os.ErrExist}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	mode := opts.Mode
	if mode == 0 {
		if st, err := os.Stat(native); err == nil {
			mode = st.Mode().Perm()
		} else {
			mode = 0o644
		}
	}
	tmp, err := tempName(p)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, native); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Remove removes a file or empty directory.
func (r *RealFS) Remove(ctx context.Context, p path.AbsPath) error {
	return os.Remove(r.native(p))
}

// RemoveAll removes p and everything under it.
func (r *RealFS) RemoveAll(ctx context.Context, p path.AbsPath) error {
	return os.RemoveAll(r.native(p))
}

// Rename renames oldp to newp.
func (r *RealFS) Rename(ctx context.Context, oldp, newp path.AbsPath) error {
	return os.Rename(r.native(oldp), r.native(newp))
}

// Chmod applies permission bits. On Windows only the read-only bit is
// meaningful, which the Go runtime maps from 0444/0666.
func (r *RealFS) Chmod(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	return os.Chmod(r.native(p), mode)
}

// Symlink creates a symbolic link at newp pointing to oldp.
func (r *RealFS) Symlink(ctx context.Context, oldp, newp path.AbsPath) error {
	return os.Symlink(r.native(oldp), r.native(newp))
}

// Readlink resolves a symlink, returning an absolute target.
func (r *RealFS) Readlink(ctx context.Context, p path.AbsPath) (path.AbsPath, error) {
	target, err := os.Readlink(r.native(p))
	if err != nil {
		return "", err
	}
	t := path.AbsPath(strings.ReplaceAll(target, `\`, "/"))
	if t.IsAbs() {
		return t, nil
	}
	rel := path.RelPath(t)
	if !rel.Valid() {
		// Relative link targets are resolved against the link's directory.
		rel = path.RelPath(strings.TrimPrefix(string(t), "./"))
	}
	return p.Dir().Join(rel), nil
}

// Link creates a hard link at newp pointing to oldp.
func (r *RealFS) Link(ctx context.Context, oldp, newp path.AbsPath) error {
	return os.Link(r.native(oldp), r.native(newp))
}

// Home returns the user's home directory.
func (r *RealFS) Home(ctx context.Context) (path.AbsPath, error) {
	r.once.Do(func() {
		h, err := os.UserHomeDir()
		if err != nil {
			r.homeE = err
			return
		}
		abs, err := path.Expand(path.ExtPath(h), r.env())
		if err != nil {
			r.homeE = err
			return
		}
		r.home = abs
	})
	return r.home, r.homeE
}

func (r *RealFS) env() path.Env {
	return path.Env{Home: "", Lookup: os.LookupEnv}
}

// VolumeInfo probes and caches volume capabilities.
func (r *RealFS) VolumeInfo(ctx context.Context, p path.AbsPath) (VolumeInfo, error) {
	root := volumeRoot(p)
	r.mu.Lock()
	if vi, ok := r.vols[root]; ok {
		r.mu.Unlock()
		return vi, nil
	}
	r.mu.Unlock()

	vi, err := r.probeVolume(ctx, root)
	if err != nil {
		return VolumeInfo{}, err
	}
	r.mu.Lock()
	r.vols[root] = vi
	r.mu.Unlock()
	return vi, nil
}

func (r *RealFS) probeVolume(ctx context.Context, root path.AbsPath) (VolumeInfo, error) {
	vi, err := volumeInfoOS(root)
	if err != nil {
		return VolumeInfo{}, err
	}
	vi.Root = root
	// Probe on the probed volume, at a stable anchor such as the user cache
	// directory. Probing in the system temp directory would describe a
	// different volume and make Caps.Hardlink/Symlink lie; probing next to the
	// target would create temporary directories in the repository or in the
	// user's config directories during read-only commands such as status.
	dir, cleanup := probeDir(root)
	if dir == "" {
		return vi, nil // capabilities stay false; caller degrades
	}
	defer cleanup()
	vi.HardlinkOK = probeHardlink(dir)
	vi.SymlinkOK = probeSymlink(dir)
	vi.JunctionOK = probeJunction(dir)
	return vi, nil
}

// probeDir returns a fresh temporary directory on the requested volume, or ""
// when no stable anchor is writable there. It only uses the user cache
// directory, the home directory, and the volume root, never the repository or
// a target directory, so read-only commands do not write next to user files.
func probeDir(root path.AbsPath) (string, func()) {
	var candidates []path.AbsPath
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		abs := path.AbsPath(cleanNative(p))
		if seen[abs.String()] {
			return
		}
		seen[abs.String()] = true
		candidates = append(candidates, abs)
	}
	if cache, err := os.UserCacheDir(); err == nil {
		add(cache)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	add(root.String())

	for _, c := range candidates {
		if volumeRoot(c) != root {
			continue
		}
		info, err := os.Stat(c.Native())
		if err != nil || !info.IsDir() {
			continue
		}
		dir, err := os.MkdirTemp(c.Native(), ".dotctl-probe-")
		if err != nil {
			continue
		}
		return dir, func() { _ = os.RemoveAll(dir) }
	}
	return "", func() {}
}

func probeSymlink(dir string) bool {
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("probe"), 0o600); err != nil {
		return false
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(src, link); err != nil {
		return false
	}
	_ = os.Remove(link)
	return true
}

func probeHardlink(dir string) bool {
	src := filepath.Join(dir, "h1")
	if err := os.WriteFile(src, []byte("probe"), 0o600); err != nil {
		return false
	}
	dst := filepath.Join(dir, "h2")
	return os.Link(src, dst) == nil
}

// tempName returns a hidden temporary name in the destination directory.
func tempName(p path.AbsPath) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return p.Dir().Native() + string(os.PathSeparator) + ".dotctl-tmp-" + hex.EncodeToString(b[:]), nil
}

func kindOf(m os.FileMode) Kind {
	switch {
	case m.IsDir():
		return KindDir
	case m&os.ModeSymlink != 0:
		return KindSymlink
	case m.IsRegular():
		return KindFile
	default:
		return KindOther
	}
}

// cleanNative converts a native path as returned by filepath.WalkDir into the
// internal form without depending on path.Expand (which needs env).
func cleanNative(native string) string {
	s := filepath.ToSlash(native)
	if !filepath.IsAbs(native) {
		if abs, err := filepath.Abs(native); err == nil {
			s = filepath.ToSlash(abs)
		}
	}
	return s
}
