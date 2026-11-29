package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

// Adopt copies discovered configuration files into the repository, backs up
// each original target into BackupDir, and replaces the target with the chosen
// link strategy (or an overwritten copy).
//
// Existing repository sources are left alone unless cfg.Force is set. File
// problems are collected and returned together; the backup snapshot is always
// committed for whatever was changed.
func Adopt(ctx context.Context, cfg AdoptConfig) (AdoptResult, error) {
	var res AdoptResult
	if cfg.FS == nil {
		return res, errors.New("scan: adopt: no filesystem")
	}

	byID := make(map[string]manifest.Dotfile, len(cfg.Entries))
	for _, d := range cfg.Entries {
		byID[manifest.EffectiveID(d)] = d
	}

	backup := apply.NewBackup(cfg.FS, cfg.BackupDir)
	var snapshot *apply.SnapshotManifest
	beginBackup := func() error {
		if snapshot != nil {
			return nil
		}
		s, err := backup.Begin(ctx)
		if err != nil {
			return err
		}
		snapshot = s
		res.BackupID = s.ID
		return nil
	}

	var errs []error
	for _, c := range cfg.Candidates {
		if !c.Managed {
			continue
		}
		d, ok := byID[c.ID]
		if !ok {
			continue
		}
		id := manifest.EffectiveID(d)
		target := c.Target
		source := path.RelPath(strings.ReplaceAll(d.Source, `\`, "/"))

		switch {
		case c.Kind == manifest.KindTree || d.Kind == manifest.KindTree:
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: "directory trees are not adopted yet; copy it manually"})
			continue
		case d.Encrypted || strings.HasSuffix(strings.ToLower(string(source)), ".age"):
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: "encrypted entries must be adopted with `dotctl add --encrypt`"})
			continue
		case d.Templated || strings.HasSuffix(strings.ToLower(string(source)), ".tmpl"):
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: "templated entries are not adopted automatically"})
			continue
		case !source.Valid():
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: fmt.Sprintf("invalid repository source %q", d.Source)})
			continue
		}

		sourceAbs := cfg.Repo.Join(source)
		info, err := cfg.FS.Lstat(ctx, target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
					Reason: "target no longer exists"})
				continue
			}
			errs = append(errs, fmt.Errorf("adopt %s: %w", target, err))
			continue
		}
		if info.Kind == fs.KindDir {
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: "target is a directory, not a file"})
			continue
		}
		if info.Kind == fs.KindSymlink && info.Link.Equal(sourceAbs) {
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: "already linked to the repository"})
			continue
		}

		link := d.Link
		if link == "" {
			link = cfg.LinkStrategy
		}
		strategy, _ := apply.ChooseStrategy(link, manifest.KindFile, string(cfg.OS), cfg.Caps)

		data, err := cfg.FS.ReadFile(ctx, target)
		if err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: read: %w", target, err))
			continue
		}
		mode := info.Mode.Perm()
		if mode == 0 {
			mode = 0o644
		}

		sourceExists, err := fs.Exists(ctx, cfg.FS, sourceAbs)
		if err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: %w", sourceAbs, err))
			continue
		}
		if sourceExists && !cfg.Force {
			existing, readErr := cfg.FS.ReadFile(ctx, sourceAbs)
			if readErr == nil && string(existing) == string(data) && strategy == apply.StrategyCopy {
				res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
					Reason: "already adopted (repository source matches)"})
				continue
			}
			res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
				Reason: fmt.Sprintf("%s already exists in the repository; use --force to overwrite it", source)})
			continue
		}

		// Preserve the original before touching it, then copy into the repo.
		if err := beginBackup(); err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: backup: %w", target, err))
			continue
		}
		if err := backup.SaveTarget(ctx, snapshot, target, info); err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: backup: %w", target, err))
			continue
		}
		if err := cfg.FS.MkdirAll(ctx, sourceAbs.Dir(), 0o755); err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: create repository directory: %w", sourceAbs, err))
			continue
		}
		if err := cfg.FS.WriteFile(ctx, sourceAbs, data, fs.WriteOptions{
			Mode: mode, Overwrite: cfg.Force,
		}); err != nil {
			if errors.Is(err, os.ErrExist) {
				res.Skipped = append(res.Skipped, SkippedAdoption{ID: id, Target: target,
					Reason: fmt.Sprintf("%s appeared while adopting; use --force to overwrite it", source)})
				continue
			}
			errs = append(errs, fmt.Errorf("adopt %s: copy into repository: %w", target, err))
			continue
		}

		if err := replaceTarget(ctx, cfg.FS, target, sourceAbs, data, mode, strategy); err != nil {
			errs = append(errs, fmt.Errorf("adopt %s: replace target: %w", target, err))
			continue
		}
		res.Adopted = append(res.Adopted, AdoptedFile{
			ID: id, Source: source, Target: target, Strategy: string(strategy),
		})
	}

	if snapshot != nil {
		if err := backup.Commit(ctx, snapshot); err != nil {
			errs = append(errs, fmt.Errorf("commit backup snapshot: %w", err))
		}
	}
	if len(errs) > 0 {
		return res, errors.Join(errs...)
	}
	return res, nil
}

// replaceTarget swaps the original target for a link (or a copy) while keeping
// the target path itself stable for anything watching it.
func replaceTarget(ctx context.Context, f fs.FS, target, source path.AbsPath, data []byte, mode os.FileMode, strategy apply.Strategy) error {
	switch strategy {
	case apply.StrategySymlink:
		if err := removeTarget(ctx, f, target); err != nil {
			return err
		}
		return f.Symlink(ctx, source, target)
	case apply.StrategyHardlink:
		if err := removeTarget(ctx, f, target); err != nil {
			return err
		}
		return f.Link(ctx, source, target)
	default:
		// Copy: the contents are already identical; rewriting makes the target
		// a managed copy and normalises its mode.
		return f.WriteFile(ctx, target, data, fs.WriteOptions{Mode: mode, Overwrite: true})
	}
}

func removeTarget(ctx context.Context, f fs.FS, target path.AbsPath) error {
	ok, err := fs.Exists(ctx, f, target)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err := f.Remove(ctx, target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
