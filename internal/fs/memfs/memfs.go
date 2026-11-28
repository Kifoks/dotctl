// Package memfs provides an in-memory fs.FS for unit tests.
//
// It implements the same semantics as RealFS for the operations dotctl uses:
// atomic writes are unnecessary, but permission bits, symlink resolution, and
// "parent must exist" rules behave the same so tests catch real bugs.
package memfs

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

type node struct {
	kind    fs.Kind
	data    []byte
	mode    os.FileMode
	modTime time.Time
	link    string
}

// FS is an in-memory filesystem.
type FS struct {
	mu    sync.Mutex
	nodes map[path.AbsPath]*node
	now   time.Time
	roots []path.AbsPath
}

var _ fs.FS = (*FS)(nil)

// New returns a memory filesystem containing only the root directory.
func New() *FS {
	m := &FS{
		nodes: make(map[path.AbsPath]*node),
		now:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	m.nodes["/"] = &node{kind: fs.KindDir, mode: 0o755, modTime: m.now}
	return m
}

// Clone returns a deep copy, useful for snapshot-based assertions.
func (m *FS) Clone() *FS {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := New()
	c.now = m.now
	for p, n := range m.nodes {
		cp := *n
		cp.data = append([]byte(nil), n.data...)
		c.nodes[p] = &cp
	}
	return c
}

func nativeKey(p path.AbsPath) path.AbsPath {
	s := p.String()
	if len(s) > 1 {
		s = strings.TrimSuffix(s, "/")
	}
	return path.AbsPath(s)
}

func (m *FS) lookup(p path.AbsPath) (*node, bool) {
	n, ok := m.nodes[nativeKey(p)]
	return n, ok
}

func notExist(p path.AbsPath) error {
	return &os.PathError{Op: "lstat", Path: p.String(), Err: os.ErrNotExist}
}

func isDir(n *node) bool { return n.kind == fs.KindDir }

func (m *FS) parentOf(p path.AbsPath) (path.AbsPath, *node, error) {
	parent := p.Dir()
	n, ok := m.lookup(parent)
	if !ok {
		return parent, nil, notExist(parent)
	}
	if !isDir(n) {
		return parent, nil, &os.PathError{Op: "mkdir", Path: parent.String(), Err: os.ErrInvalid}
	}
	return parent, n, nil
}

func (m *FS) resolve(p path.AbsPath) (path.AbsPath, error) {
	cur := nativeKey(p)
	for i := 0; i < 40; i++ {
		n, ok := m.lookup(cur)
		if !ok {
			return "", notExist(p)
		}
		if n.kind != fs.KindSymlink {
			return cur, nil
		}
		t := path.AbsPath(n.link)
		if !t.IsAbs() {
			t = cur.Dir().Join(path.RelPath(n.link))
		}
		cur = nativeKey(t)
	}
	return "", &os.PathError{Op: "stat", Path: p.String(), Err: errors.New("too many symlinks")}
}

// Stat follows symlinks.
func (m *FS) Stat(ctx context.Context, p path.AbsPath) (fs.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.resolve(p)
	if err != nil {
		return fs.FileInfo{Path: p}, err
	}
	n, _ := m.lookup(r)
	return info(p, n), nil
}

func info(p path.AbsPath, n *node) fs.FileInfo {
	fi := fs.FileInfo{Path: p, Kind: n.kind, Mode: n.mode, ModTime: n.modTime}
	if n.kind == fs.KindFile {
		fi.Size = int64(len(n.data))
	}
	if n.kind == fs.KindSymlink {
		fi.Link = path.AbsPath(n.link)
	}
	return fi
}

// Lstat does not follow symlinks.
func (m *FS) Lstat(ctx context.Context, p path.AbsPath) (fs.FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(p)
	if !ok {
		return fs.FileInfo{Path: p}, notExist(p)
	}
	return info(p, n), nil
}

// ReadFile reads a regular file, following symlinks.
func (m *FS) ReadFile(ctx context.Context, p path.AbsPath) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	n, _ := m.lookup(r)
	if n.kind == fs.KindDir {
		return nil, &os.PathError{Op: "read", Path: p.String(), Err: errors.New("is a directory")}
	}
	return append([]byte(nil), n.data...), nil
}

// ReadDir lists a directory.
func (m *FS) ReadDir(ctx context.Context, p path.AbsPath) ([]fs.DirEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	n, _ := m.lookup(r)
	if !isDir(n) {
		return nil, &os.PathError{Op: "readdir", Path: p.String(), Err: errors.New("not a directory")}
	}
	prefix := string(nativeKey(p))
	if prefix != "/" {
		prefix += "/"
	}
	var out []fs.DirEntry
	for k, child := range m.nodes {
		s := string(k)
		if s == string(nativeKey(p)) || !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := strings.TrimPrefix(s, prefix)
		if strings.Contains(rest, "/") {
			continue
		}
		out = append(out, fs.DirEntry{Name: rest, Path: path.AbsPath(s), Kind: child.kind, Size: int64(len(child.data))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// WalkDir walks the tree using the shared generic walker.
func (m *FS) WalkDir(ctx context.Context, root path.AbsPath, fn fs.WalkFunc) error {
	return fs.Walk(ctx, m, root, fn)
}

// MkdirAll creates p and parents.
func (m *FS) MkdirAll(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mode == 0 {
		mode = 0o755
	}
	components := splitAbs(p)
	cur := path.AbsPath("/")
	for _, c := range components {
		cur = cur.Join(path.RelPath(c))
		if n, ok := m.lookup(cur); ok {
			if !isDir(n) {
				return &os.PathError{Op: "mkdir", Path: cur.String(), Err: os.ErrExist}
			}
			continue
		}
		m.nodes[nativeKey(cur)] = &node{kind: fs.KindDir, mode: mode, modTime: m.now}
	}
	return nil
}

// WriteFile writes a file atomically (in memory: just set it).
func (m *FS) WriteFile(ctx context.Context, p path.AbsPath, data []byte, opts fs.WriteOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, _, err := m.parentOf(p); err != nil {
		return err
	}
	existing, ok := m.lookup(p)
	if ok && !opts.Overwrite {
		return &os.PathError{Op: "write", Path: p.String(), Err: os.ErrExist}
	}
	mode := opts.Mode
	if mode == 0 {
		if ok {
			mode = existing.mode
		} else {
			mode = 0o644
		}
	}
	m.nodes[nativeKey(p)] = &node{kind: fs.KindFile, data: append([]byte(nil), data...), mode: mode, modTime: m.now}
	return nil
}

// Remove removes a file or empty directory.
func (m *FS) Remove(ctx context.Context, p path.AbsPath) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(p)
	if !ok {
		return notExist(p)
	}
	if isDir(n) {
		entries, _ := m.ReadDirLocked(p)
		if len(entries) > 0 {
			return &os.PathError{Op: "remove", Path: p.String(), Err: errors.New("directory not empty")}
		}
	}
	delete(m.nodes, nativeKey(p))
	return nil
}

// RemoveAll removes p and everything under it.
func (m *FS) RemoveAll(ctx context.Context, p path.AbsPath) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := string(nativeKey(p))
	for k := range m.nodes {
		s := string(k)
		if s == prefix || strings.HasPrefix(s, prefix+"/") {
			delete(m.nodes, k)
		}
	}
	return nil
}

// Rename moves oldp to newp.
func (m *FS) Rename(ctx context.Context, oldp, newp path.AbsPath) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(oldp)
	if !ok {
		return notExist(oldp)
	}
	if _, _, err := m.parentOf(newp); err != nil {
		return err
	}
	m.nodes[nativeKey(newp)] = n
	delete(m.nodes, nativeKey(oldp))
	return nil
}

// Chmod sets permission bits.
func (m *FS) Chmod(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(p)
	if !ok {
		return notExist(p)
	}
	n.mode = mode
	return nil
}

// Symlink creates a symlink.
func (m *FS) Symlink(ctx context.Context, oldp, newp path.AbsPath) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, _, err := m.parentOf(newp); err != nil {
		return err
	}
	m.nodes[nativeKey(newp)] = &node{kind: fs.KindSymlink, link: oldp.String(), modTime: m.now}
	return nil
}

// Readlink returns the link target.
func (m *FS) Readlink(ctx context.Context, p path.AbsPath) (path.AbsPath, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(p)
	if !ok {
		return "", notExist(p)
	}
	if n.kind != fs.KindSymlink {
		return "", &os.PathError{Op: "readlink", Path: p.String(), Err: errors.New("not a symlink")}
	}
	return path.AbsPath(n.link), nil
}

// Link creates a hard link (copied content in memory, with the same mode).
func (m *FS) Link(ctx context.Context, oldp, newp path.AbsPath) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.lookup(oldp)
	if !ok {
		return notExist(oldp)
	}
	if _, _, err := m.parentOf(newp); err != nil {
		return err
	}
	cp := *n
	m.nodes[nativeKey(newp)] = &cp
	return nil
}

// Home returns /home/user for tests.
func (m *FS) Home(ctx context.Context) (path.AbsPath, error) { return "/home/user", nil }

// VolumeInfo reports capabilities that suit POSIX tests.
func (m *FS) VolumeInfo(ctx context.Context, p path.AbsPath) (fs.VolumeInfo, error) {
	return fs.VolumeInfo{Root: "/", FSType: "memfs", CaseSensitive: true, MaxPathLen: 4096,
		SymlinkOK: true, HardlinkOK: true}, nil
}

// SeedFile creates a file and its parents, for test setup.
func (m *FS) SeedFile(p path.AbsPath, data string, mode os.FileMode) error {
	if err := m.MkdirAll(context.Background(), p.Dir(), 0o755); err != nil {
		return err
	}
	return m.WriteFile(context.Background(), p, []byte(data), fs.WriteOptions{Mode: mode, Overwrite: true})
}

// SeedDir creates a directory and its parents.
func (m *FS) SeedDir(p path.AbsPath) error {
	return m.MkdirAll(context.Background(), p, 0o755)
}

func (m *FS) ReadDirLocked(p path.AbsPath) ([]fs.DirEntry, error) {
	// Caller holds mu.
	r, err := m.resolve(p)
	if err != nil {
		return nil, err
	}
	_ = r
	var out []fs.DirEntry
	prefix := string(nativeKey(p))
	if prefix != "/" {
		prefix += "/"
	}
	for k, child := range m.nodes {
		s := string(k)
		if s == string(nativeKey(p)) || !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := strings.TrimPrefix(s, prefix)
		if strings.Contains(rest, "/") {
			continue
		}
		out = append(out, fs.DirEntry{Name: rest, Path: path.AbsPath(s), Kind: child.kind, Size: int64(len(child.data))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func splitAbs(p path.AbsPath) []string {
	s := strings.TrimPrefix(p.String(), "/")
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}
