package fs

import (
	"context"
	"errors"
	"os"
	"sort"
	"sync"

	"github.com/dotctl/dotctl/internal/path"
)

// Change records one mutation that a dry run would have performed.
type Change struct {
	// Op is one of: mkdir, write, symlink, hardlink, remove, removeall,
	// rename, chmod, junction.
	Op      string
	Path    path.AbsPath
	Target  path.AbsPath
	Existed bool
	OldMode os.FileMode
	NewMode os.FileMode
	// NewBytes is populated for text writes so the differ can render a
	// preview without re-reading the source.
	NewBytes []byte
	// Note is a human-readable remark ("would create parent directory").
	Note string
}

// DryRunFS decorates an FS: reads pass through (with an overlay for paths this
// same dry run would have written), every mutation is recorded and discarded.
//
// This is the whole implementation of --dry-run.
type DryRunFS struct {
	base FS

	mu      sync.Mutex
	changes []Change
	overlay map[string]*overlayEntry
}

type overlayEntry struct {
	path    path.AbsPath
	info    FileInfo
	data    []byte
	removed bool
}

var _ FS = (*DryRunFS)(nil)

// NewDryRunFS wraps base.
func NewDryRunFS(base FS) *DryRunFS {
	return &DryRunFS{base: base, overlay: make(map[string]*overlayEntry)}
}

// Changes returns a copy of the recorded changes in order.
func (d *DryRunFS) Changes() []Change {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Change(nil), d.changes...)
}

func (d *DryRunFS) record(c Change) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.changes = append(d.changes, c)
}

func (d *DryRunFS) over(p path.AbsPath) (e *overlayEntry, present, removed bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.overlay[p.Key()]
	if !ok {
		return nil, false, false
	}
	if e.removed {
		return nil, false, true
	}
	return e, true, false
}

func (d *DryRunFS) setOverlay(p path.AbsPath, e *overlayEntry) {
	e.path = p
	d.mu.Lock()
	defer d.mu.Unlock()
	d.overlay[p.Key()] = e
}

// Stat follows symlinks, respecting the overlay.
func (d *DryRunFS) Stat(ctx context.Context, p path.AbsPath) (FileInfo, error) {
	if e, present, removed := d.over(p); present {
		if e.info.Kind == KindSymlink {
			return d.base.Stat(ctx, e.info.Link)
		}
		return e.info, nil
	} else if removed {
		return FileInfo{Path: p}, &os.PathError{Op: "stat", Path: p.String(), Err: os.ErrNotExist}
	}
	return d.base.Stat(ctx, p)
}

// Lstat does not follow symlinks, respecting the overlay.
func (d *DryRunFS) Lstat(ctx context.Context, p path.AbsPath) (FileInfo, error) {
	if e, present, removed := d.over(p); present {
		return e.info, nil
	} else if removed {
		return FileInfo{Path: p}, &os.PathError{Op: "lstat", Path: p.String(), Err: os.ErrNotExist}
	}
	return d.base.Lstat(ctx, p)
}

// ReadFile reads a file, respecting the overlay.
func (d *DryRunFS) ReadFile(ctx context.Context, p path.AbsPath) ([]byte, error) {
	if e, present, removed := d.over(p); present {
		if e.info.Kind != KindFile {
			return nil, &os.PathError{Op: "read", Path: p.String(), Err: errors.New("not a regular file")}
		}
		return append([]byte(nil), e.data...), nil
	} else if removed {
		return nil, &os.PathError{Op: "read", Path: p.String(), Err: os.ErrNotExist}
	}
	return d.base.ReadFile(ctx, p)
}

// ReadDir merges the base listing with overlay entries.
func (d *DryRunFS) ReadDir(ctx context.Context, p path.AbsPath) ([]DirEntry, error) {
	base, err := d.base.ReadDir(ctx, p)
	if err != nil {
		base = nil
	}
	byName := make(map[string]DirEntry, len(base))
	for _, e := range base {
		byName[e.Name] = e
	}
	d.mu.Lock()
	for _, e := range d.overlay {
		child := e.path
		if child.Dir().Key() != p.Key() {
			continue
		}
		name := child.Base()
		if e.removed {
			delete(byName, name)
			continue
		}
		byName[name] = DirEntry{Name: name, Path: child, Kind: e.info.Kind, Size: e.info.Size}
	}
	d.mu.Unlock()
	out := make([]DirEntry, 0, len(byName))
	for _, e := range byName {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if len(out) == 0 && err != nil {
		return nil, err
	}
	return out, nil
}

// WalkDir walks the tree, respecting the overlay.
func (d *DryRunFS) WalkDir(ctx context.Context, root path.AbsPath, fn WalkFunc) error {
	return Walk(ctx, d, root, fn)
}

// MkdirAll records the directories it would create.
func (d *DryRunFS) MkdirAll(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o755
	}
	components := splitComponents(string(p))
	cur := path.AbsPath("/")
	if vi, err := d.base.VolumeInfo(ctx, p); err == nil && vi.Root != "" {
		cur = vi.Root
	}
	for _, c := range components {
		cur = cur.Join(path.RelPath(c))
		if _, err := d.Stat(ctx, cur); err == nil {
			continue
		}
		d.setOverlay(cur, &overlayEntry{info: FileInfo{Path: cur, Kind: KindDir, Mode: mode}})
		d.record(Change{Op: "mkdir", Path: cur, NewMode: mode})
	}
	return nil
}

// WriteFile records a write and makes it visible to later reads.
func (d *DryRunFS) WriteFile(ctx context.Context, p path.AbsPath, data []byte, opts WriteOptions) error {
	existing, statErr := d.Lstat(ctx, p)
	existed := statErr == nil
	if existed && !opts.Overwrite {
		return &os.PathError{Op: "write", Path: p.String(), Err: os.ErrExist}
	}
	mode := opts.Mode
	if mode == 0 {
		if existed {
			mode = existing.Mode
		} else {
			mode = 0o644
		}
	}
	if err := d.ensureParents(ctx, p); err != nil {
		return err
	}
	d.setOverlay(p, &overlayEntry{
		info: FileInfo{Path: p, Kind: KindFile, Size: int64(len(data)), Mode: mode},
		data: append([]byte(nil), data...),
	})
	d.record(Change{
		Op: "write", Path: p, Existed: existed,
		OldMode: existing.Mode, NewMode: mode,
		NewBytes: append([]byte(nil), data...),
	})
	return nil
}

func (d *DryRunFS) ensureParents(ctx context.Context, p path.AbsPath) error {
	parent := p.Dir()
	if _, err := d.Stat(ctx, parent); err == nil {
		return nil
	}
	return d.MkdirAll(ctx, parent, 0o755)
}

// Remove records a removal.
func (d *DryRunFS) Remove(ctx context.Context, p path.AbsPath) error {
	info, err := d.Lstat(ctx, p)
	if err != nil {
		return err
	}
	d.setOverlay(p, &overlayEntry{removed: true})
	d.record(Change{Op: "remove", Path: p, Existed: true, OldMode: info.Mode})
	return nil
}

// RemoveAll records a recursive removal.
func (d *DryRunFS) RemoveAll(ctx context.Context, p path.AbsPath) error {
	_ = d.WalkDir(ctx, p, func(cp path.AbsPath, info FileInfo, err error) error {
		if err != nil {
			return nil
		}
		d.setOverlay(cp, &overlayEntry{removed: true})
		return nil
	})
	d.record(Change{Op: "removeall", Path: p})
	return nil
}

// Rename records a rename.
func (d *DryRunFS) Rename(ctx context.Context, oldp, newp path.AbsPath) error {
	info, err := d.Lstat(ctx, oldp)
	if err != nil {
		return err
	}
	if err := d.ensureParents(ctx, newp); err != nil {
		return err
	}
	data, _ := d.ReadFile(ctx, oldp)
	d.setOverlay(oldp, &overlayEntry{removed: true})
	d.setOverlay(newp, &overlayEntry{info: info, data: data})
	d.record(Change{Op: "rename", Path: newp, Target: oldp, Existed: true})
	return nil
}

// Chmod records a mode change.
func (d *DryRunFS) Chmod(ctx context.Context, p path.AbsPath, mode os.FileMode) error {
	info, err := d.Lstat(ctx, p)
	if err != nil {
		return err
	}
	e, present, _ := d.over(p)
	if !present {
		e = &overlayEntry{info: info}
		if data, err := d.base.ReadFile(ctx, p); err == nil {
			e.data = data
		}
	}
	e.info.Mode = mode
	d.setOverlay(p, e)
	d.record(Change{Op: "chmod", Path: p, OldMode: info.Mode, NewMode: mode})
	return nil
}

// Symlink records a symlink creation.
func (d *DryRunFS) Symlink(ctx context.Context, oldp, newp path.AbsPath) error {
	if _, err := d.Lstat(ctx, newp); err == nil {
		return &os.PathError{Op: "symlink", Path: newp.String(), Err: os.ErrExist}
	}
	if err := d.ensureParents(ctx, newp); err != nil {
		return err
	}
	d.setOverlay(newp, &overlayEntry{info: FileInfo{Path: newp, Kind: KindSymlink, Link: oldp}})
	d.record(Change{Op: "symlink", Path: newp, Target: oldp})
	return nil
}

// Readlink reads a link target, respecting the overlay.
func (d *DryRunFS) Readlink(ctx context.Context, p path.AbsPath) (path.AbsPath, error) {
	if e, present, removed := d.over(p); present {
		if e.info.Kind != KindSymlink {
			return "", &os.PathError{Op: "readlink", Path: p.String(), Err: errors.New("not a symlink")}
		}
		return e.info.Link, nil
	} else if removed {
		return "", &os.PathError{Op: "readlink", Path: p.String(), Err: os.ErrNotExist}
	}
	return d.base.Readlink(ctx, p)
}

// Link records a hard link creation.
func (d *DryRunFS) Link(ctx context.Context, oldp, newp path.AbsPath) error {
	if _, err := d.Lstat(ctx, newp); err == nil {
		return &os.PathError{Op: "link", Path: newp.String(), Err: os.ErrExist}
	}
	if err := d.ensureParents(ctx, newp); err != nil {
		return err
	}
	info, err := d.Lstat(ctx, oldp)
	if err != nil {
		return err
	}
	data, _ := d.ReadFile(ctx, oldp)
	d.setOverlay(newp, &overlayEntry{info: info, data: data})
	d.record(Change{Op: "hardlink", Path: newp, Target: oldp})
	return nil
}

// VolumeInfo passes through.
func (d *DryRunFS) VolumeInfo(ctx context.Context, p path.AbsPath) (VolumeInfo, error) {
	return d.base.VolumeInfo(ctx, p)
}

// Home passes through.
func (d *DryRunFS) Home(ctx context.Context) (path.AbsPath, error) { return d.base.Home(ctx) }

func splitComponents(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '/' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
