package apply

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// SnapshotEntry records one backed-up target.
type SnapshotEntry struct {
	Target string `json:"target"`
	Kind   string `json:"kind"`
	Blob   string `json:"blob,omitempty"`
	Link   string `json:"link,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

// SnapshotManifest is the snapshot metadata file.
type SnapshotManifest struct {
	ID        string          `json:"id"`
	CreatedAt time.Time       `json:"created_at"`
	Entries   []SnapshotEntry `json:"entries"`
}

// Backup is the content-addressed backup store under <state>/backups.
type Backup struct {
	root path.AbsPath
	f    fs.FS
}

// NewBackup returns a Backup rooted at dir.
func NewBackup(f fs.FS, dir path.AbsPath) *Backup { return &Backup{root: dir, f: f} }

// Root returns the backup directory.
func (b *Backup) Root() path.AbsPath { return b.root }

func (b *Backup) blobs() path.AbsPath     { return b.root.Join("blobs") }
func (b *Backup) snapshots() path.AbsPath { return b.root.Join("snapshots") }

// Begin creates a new snapshot directory.
func (b *Backup) Begin(ctx context.Context) (*SnapshotManifest, error) {
	if err := b.f.MkdirAll(ctx, b.blobs(), 0o700); err != nil {
		return nil, err
	}
	if err := b.f.MkdirAll(ctx, b.snapshots(), 0o700); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var rnd [3]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	id := now.Format("20060102T150405Z") + "-" + hex.EncodeToString(rnd[:])
	return &SnapshotManifest{ID: id, CreatedAt: now}, nil
}

// SaveTarget records the current state of target into the snapshot. Directory
// trees are recorded recursively, so a restore brings back their contents and
// not just an empty directory. Files are copied into the blob store.
func (b *Backup) SaveTarget(ctx context.Context, s *SnapshotManifest, target path.AbsPath, info fs.FileInfo) error {
	switch info.Kind {
	case fs.KindDir:
		s.Entries = append(s.Entries, SnapshotEntry{Target: target.String(), Kind: "dir", Mode: osFileMode(info.Mode)})
		entries, err := b.f.ReadDir(ctx, target)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			childInfo, err := b.f.Lstat(ctx, entry.Path)
			if err != nil {
				return err
			}
			if err := b.SaveTarget(ctx, s, entry.Path, childInfo); err != nil {
				return err
			}
		}
		return nil
	case fs.KindSymlink:
		s.Entries = append(s.Entries, SnapshotEntry{Target: target.String(), Kind: "symlink", Link: info.Link.String()})
	case fs.KindFile:
		data, err := b.f.ReadFile(ctx, target)
		if err != nil {
			return err
		}
		sum := Hash(data)
		blob := b.blobs().Join(path.RelPath(sum))
		if ok, err := fs.Exists(ctx, b.f, blob); err != nil {
			return err
		} else if !ok {
			if err := b.f.WriteFile(ctx, blob, data, fs.WriteOptions{Mode: 0o600}); err != nil {
				return err
			}
		}
		s.Entries = append(s.Entries, SnapshotEntry{Target: target.String(), Kind: "file", Blob: sum, Mode: osFileMode(info.Mode)})
	default:
		return nil
	}
	return nil
}

// Commit writes the snapshot manifest. It is a no-op for empty snapshots.
func (b *Backup) Commit(ctx context.Context, s *SnapshotManifest) error {
	if len(s.Entries) == 0 {
		return nil
	}
	dir := b.snapshots().Join(path.RelPath(s.ID))
	if err := b.f.MkdirAll(ctx, dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return b.f.WriteFile(ctx, dir.Join("snapshot.json"), data, fs.WriteOptions{Mode: 0o600})
}

// List returns snapshots, newest first.
func (b *Backup) List(ctx context.Context) ([]SnapshotManifest, error) {
	entries, err := b.f.ReadDir(ctx, b.snapshots())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []SnapshotManifest
	for _, e := range entries {
		if e.Kind != fs.KindDir {
			continue
		}
		data, err := b.f.ReadFile(ctx, e.Path.Join("snapshot.json"))
		if err != nil {
			continue
		}
		var m SnapshotManifest
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.ID == "" {
			m.ID = e.Name
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// Restore re-materialises a snapshot.
func (b *Backup) Restore(ctx context.Context, id string) (int, error) {
	dir := b.snapshots().Join(path.RelPath(id))
	data, err := b.f.ReadFile(ctx, dir.Join("snapshot.json"))
	if err != nil {
		return 0, fmt.Errorf("backup %s: %w", id, err)
	}
	var m SnapshotManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return 0, err
	}
	restored := 0
	for _, e := range m.Entries {
		target := path.AbsPath(e.Target)
		switch e.Kind {
		case "dir":
			if err := b.f.MkdirAll(ctx, target, 0o755); err != nil {
				return restored, err
			}
		case "symlink":
			if err := b.f.MkdirAll(ctx, target.Dir(), 0o755); err != nil {
				return restored, err
			}
			_ = b.f.Remove(ctx, target)
			if err := b.f.Symlink(ctx, path.AbsPath(e.Link), target); err != nil {
				return restored, err
			}
		case "file":
			blob, err := b.f.ReadFile(ctx, b.blobs().Join(path.RelPath(e.Blob)))
			if err != nil {
				return restored, err
			}
			mode, _ := parseFileMode(e.Mode, 0o644)
			if err := b.f.MkdirAll(ctx, target.Dir(), 0o755); err != nil {
				return restored, err
			}
			if err := b.f.WriteFile(ctx, target, blob, fs.WriteOptions{Mode: mode, Overwrite: true}); err != nil {
				return restored, err
			}
		}
		restored++
	}
	return restored, nil
}

// Prune keeps the newest keep snapshots and removes unreferenced blobs.
func (b *Backup) Prune(ctx context.Context, keep int) (removed int, err error) {
	if keep < 0 {
		keep = 0
	}
	list, err := b.List(ctx)
	if err != nil {
		return 0, err
	}
	live := map[string]bool{}
	kept := 0
	for _, s := range list {
		if kept < keep {
			kept++
			for _, e := range s.Entries {
				if e.Blob != "" {
					live[e.Blob] = true
				}
			}
			continue
		}
		if err := b.f.RemoveAll(ctx, b.snapshots().Join(path.RelPath(s.ID))); err != nil {
			return removed, err
		}
		removed++
	}
	blobs, err := b.f.ReadDir(ctx, b.blobs())
	if err != nil {
		return removed, nil
	}
	for _, e := range blobs {
		if e.Kind != fs.KindFile || live[e.Name] {
			continue
		}
		if err := b.f.Remove(ctx, e.Path); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// RestoreTargets lists the snapshot's targets, for display.
func (s SnapshotManifest) RestoreTargets() []string {
	out := make([]string, 0, len(s.Entries))
	for _, e := range s.Entries {
		out = append(out, e.Target)
	}
	return out
}

// String renders a short summary.
func (s SnapshotManifest) String() string {
	return fmt.Sprintf("%s (%s, %d entries)", s.ID, s.CreatedAt.Format(time.RFC3339), len(s.Entries))
}

func parseFileMode(s string, def os.FileMode) (os.FileMode, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	var mode os.FileMode
	for _, r := range s {
		if r < '0' || r > '7' {
			return def, fmt.Errorf("invalid mode %q", s)
		}
		mode = mode*8 + os.FileMode(r-'0')
	}
	if mode == 0 {
		return def, nil
	}
	return mode, nil
}
