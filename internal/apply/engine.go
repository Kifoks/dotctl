package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// Report is the outcome of an apply run.
type Report struct {
	Changed   []string
	UpToDate  []string
	Skipped   []string
	Conflicts []string
	Failed    []string
	Errors    []error
	BackupID  string
	// Packages is filled by the caller (package adapters live above this
	// package).
	Packages map[string]int
}

// ErrJunctionUnsupported means the filesystem cannot create junctions.
var ErrJunctionUnsupported = errors.New("apply: junction creation is not supported by this filesystem")

// Diff renders the plan as a preview.
func (e *Engine) Diff(ctx context.Context, plan *Plan) (*DiffSet, error) {
	set := &DiffSet{}
	for _, ep := range plan.Entries {
		if ep.Skip {
			continue
		}
		if ep.Drift && len(ep.Actions) > 0 && !plan.Force {
			set.Files = append(set.Files, FileDiff{
				EntryID: ep.Entry.ID,
				Target:  ep.Entry.Target,
				Kind:    "conflict",
				Note:    ep.DriftNote,
			})
		}
		for _, a := range ep.Actions {
			switch a.Kind {
			case ActionMkdir:
				continue
			case ActionWrite:
				old, existed, err := fs.ReadFileIfExists(ctx, e.FS, a.Target)
				if err != nil {
					return nil, err
				}
				kind := "create"
				if existed {
					kind = "update"
				}
				diffText, binary := UnifiedDiff("a/"+a.Target.String(), "b/"+a.Target.String(), old, a.Content)
				set.Files = append(set.Files, FileDiff{
					EntryID: a.EntryID, Target: a.Target, Kind: kind,
					Binary: binary, Unified: diffText,
				})
			case ActionRemove:
				set.Files = append(set.Files, FileDiff{
					EntryID: a.EntryID, Target: a.Target, Kind: "remove",
					Note: a.Reason,
				})
			case ActionSymlink, ActionHardlink, ActionJunction:
				set.Files = append(set.Files, FileDiff{
					EntryID: a.EntryID, Target: a.Target, Kind: "link",
					Note: describeStrategy(Strategy(a.Kind), a.LinkTo.String()),
				})
			case ActionChmod:
				set.Files = append(set.Files, FileDiff{
					EntryID: a.EntryID, Target: a.Target, Kind: "mode",
					Note: fmt.Sprintf("mode %04o -> %04o", a.OldMode.Perm(), a.Mode.Perm()),
				})
			}
		}
	}
	return set, nil
}

// ConflictPolicy returns the effective conflict policy for an entry.
func ConflictPolicy(entry EntryPlan, opts Options) string {
	if opts.Force {
		return "overwrite"
	}
	if opts.OnConflict != "" {
		return opts.OnConflict
	}
	return "abort"
}

// Apply executes the plan. It is a no-op under DryRunFS.
func (e *Engine) Apply(ctx context.Context, plan *Plan, opts Options) (Report, error) {
	report := Report{Packages: map[string]int{}}
	var snapshot *SnapshotManifest
	var applyErr error

	maybeBackup := func(target path.AbsPath) error {
		if e.Backup == nil {
			return nil
		}
		info, err := e.FS.Lstat(ctx, target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if snapshot == nil {
			snapshot, err = e.Backup.Begin(ctx)
			if err != nil {
				return err
			}
			report.BackupID = snapshot.ID
		}
		for _, existing := range snapshot.Entries {
			if existing.Target == target.String() {
				return nil
			}
		}
		return e.Backup.SaveTarget(ctx, snapshot, target, info)
	}

	for i, ep := range plan.Entries {
		if opts.OnProgress != nil {
			opts.OnProgress(i+1, len(plan.Entries), ep.Entry.ID, ep.Entry.Target)
		}
		if ep.Skip {
			report.Skipped = append(report.Skipped, ep.Entry.ID+": "+ep.SkipReason)
			continue
		}
		if len(ep.Actions) == 0 {
			report.UpToDate = append(report.UpToDate, ep.Entry.ID)
			continue
		}
		if ep.Drift {
			switch ConflictPolicy(ep, opts) {
			case "abort":
				report.Conflicts = append(report.Conflicts, ep.Entry.ID+": "+ep.DriftNote)
				continue
			case "keep":
				report.Skipped = append(report.Skipped, ep.Entry.ID+": kept local changes")
				continue
			}
		}

		entryFailed := false
		for _, a := range ep.Actions {
			if a.Kind != ActionMkdir {
				if err := maybeBackup(a.Target); err != nil {
					report.Errors = append(report.Errors, err)
					report.Failed = append(report.Failed, ep.Entry.ID)
					entryFailed = true
					break
				}
			}
			if err := e.execAction(ctx, a); err != nil {
				if errors.Is(err, context.Canceled) {
					return report, err
				}
				report.Errors = append(report.Errors, fmt.Errorf("%s: %w", a.Target, err))
				entryFailed = true
				break
			}
			e.recordActionState(a)
		}
		if entryFailed {
			report.Failed = append(report.Failed, ep.Entry.ID)
			if opts.Strict {
				applyErr = fmt.Errorf("apply aborted: entry %s failed", ep.Entry.ID)
				break
			}
			continue
		}
		report.Changed = append(report.Changed, ep.Entry.ID)
	}

	if snapshot != nil && e.Backup != nil {
		if err := e.Backup.Commit(ctx, snapshot); err != nil {
			report.Errors = append(report.Errors, fmt.Errorf("commit backup: %w", err))
		}
	}
	if e.State != nil && len(report.Changed) > 0 {
		if err := e.State.Save(ctx); err != nil {
			report.Errors = append(report.Errors, fmt.Errorf("save state: %w", err))
		}
	}
	if applyErr == nil && len(report.Errors) > 0 && opts.Strict {
		applyErr = report.Errors[0]
	}
	return report, applyErr
}

func (e *Engine) execAction(ctx context.Context, a Action) error {
	switch a.Kind {
	case ActionMkdir:
		mode := a.Mode
		if mode == 0 {
			mode = 0o755
		}
		return e.FS.MkdirAll(ctx, a.Target, mode)
	case ActionWrite:
		mode := a.Mode
		if mode == 0 {
			mode = 0o644
		}
		return e.FS.WriteFile(ctx, a.Target, a.Content, fs.WriteOptions{Mode: mode, Overwrite: true})
	case ActionRemove:
		if err := e.FS.Remove(ctx, a.Target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case ActionSymlink:
		if err := e.removeIfExists(ctx, a.Target); err != nil {
			return err
		}
		return e.FS.Symlink(ctx, a.LinkTo, a.Target)
	case ActionHardlink:
		return e.linkAtomic(ctx, a.LinkTo, a.Target)
	case ActionJunction:
		j, ok := e.FS.(fs.Junctioner)
		if !ok {
			return ErrJunctionUnsupported
		}
		if err := e.removeIfExists(ctx, a.Target); err != nil {
			return err
		}
		return j.Junction(ctx, a.LinkTo, a.Target)
	case ActionChmod:
		return e.FS.Chmod(ctx, a.Target, a.Mode)
	default:
		return fmt.Errorf("unknown action %q", a.Kind)
	}
}

// linkAtomic creates a hard link under a temporary name first and only then
// swaps it into place, so a failing Link (for example EXDEV across volumes)
// never deletes the user's existing file.
func (e *Engine) linkAtomic(ctx context.Context, src, target path.AbsPath) error {
	tmp := path.AbsPath(fmt.Sprintf("%s.dotctl-tmp-%d-%d", target.String(), os.Getpid(), time.Now().UnixNano()))
	if err := e.FS.Link(ctx, src, tmp); err != nil {
		return fmt.Errorf("create hard link %s -> %s: %w (source and target must be on the same volume; use link = \"copy\")", src, target, err)
	}
	if err := e.FS.Rename(ctx, tmp, target); err == nil {
		return nil
	}
	// The rename can fail when something already occupies the target (for
	// example a directory); remove it and retry, keeping the tmp link as the
	// fallback copy as long as possible.
	if err := e.removeIfExists(ctx, target); err != nil {
		_ = e.FS.Remove(ctx, tmp)
		return err
	}
	if err := e.FS.Rename(ctx, tmp, target); err != nil {
		_ = e.FS.Remove(ctx, tmp)
		return err
	}
	return nil
}

func (e *Engine) removeIfExists(ctx context.Context, target path.AbsPath) error {
	ok, err := fs.Exists(ctx, e.FS, target)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	info, err := e.FS.Lstat(ctx, target)
	if err != nil {
		return err
	}
	if info.Kind == fs.KindDir {
		return e.FS.RemoveAll(ctx, target)
	}
	if err := e.FS.Remove(ctx, target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (e *Engine) recordActionState(a Action) {
	if e.State == nil || a.StateKey == "" {
		return
	}
	switch a.Kind {
	case ActionWrite:
		e.State.Record(a.StateKey, EntryState{
			Target: a.Target.String(), Kind: "file",
			Mode: osFileMode(a.Mode), SHA256: Hash(a.Content),
			SourceID: entryIDOf(a),
		})
	case ActionSymlink, ActionJunction:
		e.State.Record(a.StateKey, EntryState{
			Target: a.Target.String(), Kind: "symlink",
			Link: a.LinkTo.String(), LinkStrat: string(a.Kind),
			SourceID: entryIDOf(a),
		})
	case ActionHardlink:
		e.State.Record(a.StateKey, EntryState{
			Target: a.Target.String(), Kind: "hardlink",
			Link: a.LinkTo.String(), LinkStrat: "hardlink",
			SourceID: entryIDOf(a),
		})
	case ActionChmod:
		prev, ok := e.State.Entry(a.StateKey)
		if !ok {
			prev = EntryState{Target: a.Target.String(), Kind: "file", SourceID: entryIDOf(a)}
		}
		prev.Mode = osFileMode(a.Mode)
		e.State.Record(a.StateKey, prev)
	case ActionRemove:
		e.State.Forget(a.StateKey)
	}
}

func entryIDOf(a Action) string { return a.EntryID }
