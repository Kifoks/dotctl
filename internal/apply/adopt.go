package apply

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

// AdoptedSource records one repository source imported from the system target.
type AdoptedSource struct {
	EntryID string
	Source  path.AbsPath
	Target  path.AbsPath
}

// AdoptMissing copies each missing repository source from its system target.
//
// Only plain file entries can be reversed this way. Encrypted and templated
// sources cannot be reconstructed from the rendered target, and directory
// trees are adopted by `dotctl scan --adopt`; those are reported in warnings
// and left missing so planning fails with a clear error.
func (e *Engine) AdoptMissing(ctx context.Context, resolved *manifest.Resolved, onlyIDs []string) (adopted []AdoptedSource, warnings []string, err error) {
	for _, entry := range resolved.Entries {
		if len(onlyIDs) > 0 && !containsID(onlyIDs, entry.ID) {
			continue
		}
		src := e.Repo.Join(entry.Source)
		exists, err := fs.Exists(ctx, e.FS, src)
		if err != nil {
			return adopted, warnings, fmt.Errorf("dotfiles.%s: check source %s: %w", entry.ID, src, err)
		}
		if exists {
			continue
		}

		switch {
		case entry.Encrypted:
			warnings = append(warnings, fmt.Sprintf("%s: encrypted source %s is missing; restore it from version control or re-add it", entry.ID, entry.Source))
			continue
		case entry.Templated:
			warnings = append(warnings, fmt.Sprintf("%s: templated source %s is missing; restore it from version control or re-add it", entry.ID, entry.Source))
			continue
		case entry.Kind == manifest.KindTree:
			warnings = append(warnings, fmt.Sprintf("%s: directory tree %s is missing; adopt it with `dotctl scan --adopt`", entry.ID, entry.Source))
			continue
		}

		info, statErr := e.FS.Lstat(ctx, entry.Target)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("%s: source %s is missing and target %s does not exist; nothing to adopt", entry.ID, entry.Source, entry.Target))
				continue
			}
			return adopted, warnings, fmt.Errorf("dotfiles.%s: inspect target %s: %w", entry.ID, entry.Target, statErr)
		}
		if info.Kind == fs.KindDir {
			warnings = append(warnings, fmt.Sprintf("%s: target %s is a directory, not a file", entry.ID, entry.Target))
			continue
		}
		data, readErr := e.FS.ReadFile(ctx, entry.Target)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				warnings = append(warnings, fmt.Sprintf("%s: target %s does not resolve to a readable file (dangling link?); restore the source", entry.ID, entry.Target))
				continue
			}
			return adopted, warnings, fmt.Errorf("dotfiles.%s: read target %s: %w", entry.ID, entry.Target, readErr)
		}

		mode := entry.Mode
		if mode == 0 {
			mode = info.Mode.Perm()
		}
		if mode == 0 {
			mode = 0o644
		}
		if err := e.FS.MkdirAll(ctx, src.Dir(), 0o755); err != nil {
			return adopted, warnings, fmt.Errorf("dotfiles.%s: create source directory: %w", entry.ID, err)
		}
		if err := e.FS.WriteFile(ctx, src, data, fs.WriteOptions{Mode: mode, Overwrite: false}); err != nil {
			if errors.Is(err, os.ErrExist) {
				// Another process created it between the check and the write.
				continue
			}
			return adopted, warnings, fmt.Errorf("dotfiles.%s: copy %s into the repo: %w", entry.ID, entry.Target, err)
		}
		adopted = append(adopted, AdoptedSource{EntryID: entry.ID, Source: src, Target: entry.Target})
	}
	return adopted, warnings, nil
}
