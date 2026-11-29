package apply

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/template"
)

// ActionKind is a single filesystem operation.
type ActionKind string

// Action kinds.
const (
	ActionMkdir    ActionKind = "mkdir"
	ActionWrite    ActionKind = "write"
	ActionSymlink  ActionKind = "symlink"
	ActionHardlink ActionKind = "hardlink"
	ActionJunction ActionKind = "junction"
	ActionRemove   ActionKind = "remove"
	ActionChmod    ActionKind = "chmod"
)

// Action is one planned mutation.
type Action struct {
	Kind ActionKind
	// EntryID is the manifest entry this action belongs to.
	EntryID string
	// StateKey is the state-store key for this target (entry id, or
	// "id::rel" for files inside a tree).
	StateKey string
	Target   path.AbsPath
	// LinkTo is the link target for link actions.
	LinkTo path.AbsPath
	// Content is the desired bytes for write actions.
	Content []byte
	Mode    os.FileMode
	OldMode os.FileMode
	Reason  string
}

// ErrSourceMissing reports a manifest entry whose repository source does not
// exist yet. It is a plain file that can be imported from the system with
// `dotctl apply --adopt-missing`, or an encrypted/templated source that has to
// be restored or re-added.
var ErrSourceMissing = errors.New("source file missing in repo")

// SourceMissingError names the entry, source, and target of a missing source.
type SourceMissingError struct {
	EntryID   string
	Source    path.RelPath
	Target    path.AbsPath
	Encrypted bool
	Templated bool
	Tree      bool
}

func (e *SourceMissingError) Error() string {
	hint := "restore it from version control or re-add it with `dotctl add`"
	if !e.Encrypted && !e.Templated && !e.Tree {
		hint = fmt.Sprintf("run `dotctl apply --adopt-missing` to copy %s into it", e.Target)
	}
	return fmt.Sprintf("dotfiles.%s: Source file missing in repo: %s (target %s; %s)",
		e.EntryID, e.Source, e.Target, hint)
}

// Unwrap makes errors.Is(err, ErrSourceMissing) work.
func (e *SourceMissingError) Unwrap() error { return ErrSourceMissing }

func (e *Engine) sourceMissing(entry manifest.Entry) error {
	return &SourceMissingError{
		EntryID: entry.ID, Source: entry.Source, Target: entry.Target,
		Encrypted: entry.Encrypted, Templated: entry.Templated,
		Tree: entry.Kind == manifest.KindTree,
	}
}

// EntryPlan is the plan for one manifest entry.
type EntryPlan struct {
	Entry      manifest.Entry
	Actions    []Action
	Present    bool
	Skip       bool
	SkipReason string
	Drift      bool
	DriftNote  string
	Notes      []string
}

// Plan is the full set of planned changes.
type Plan struct {
	Entries   []EntryPlan
	Conflicts []string
	Warnings  []string
	// Force records that conflicts are to be overwritten, which changes how
	// the diff is rendered.
	Force bool
}

// Changed counts entries with at least one action.
func (p *Plan) Changed() int {
	n := 0
	for _, e := range p.Entries {
		if len(e.Actions) > 0 && !e.Skip {
			n++
		}
	}
	return n
}

// Empty reports whether nothing would change.
func (p *Plan) Empty() bool { return p.Changed() == 0 }

// Options controls planning and applying.
type Options struct {
	Force      bool
	OnConflict string
	OnlyIDs    []string
	DryRun     bool
	Strict     bool
	// OnProgress is called before each entry is applied. index is 1-based and
	// total is the number of planned entries. Callers use it for progress
	// output; it must not mutate the plan.
	OnProgress func(index, total int, entryID string, target path.AbsPath)
}

// Engine plans and applies changes.
type Engine struct {
	FS      fs.FS
	Repo    path.AbsPath
	Home    path.AbsPath
	OS      string
	Arch    string
	Host    string
	User    string
	Shell   string
	IsWSL   bool
	Profile string

	Renderer template.Renderer
	Crypto   crypto.Engine
	Vault    func(string) (string, error)
	Caps     platform.Capabilities

	State  *Store
	Backup *Backup
	Log    *slog.Logger
	Env    func(string) string
}

// New builds an Engine.
func New(cfg Engine) *Engine { return &cfg }

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

// Plan computes the actions needed to converge the entries.
func (e *Engine) Plan(ctx context.Context, resolved *manifest.Resolved, opts Options) (*Plan, error) {
	e.log().Debug("apply: plan",
		"repo", e.Repo.String(),
		"home", e.Home.String(),
		"os", e.OS,
		"entries", len(resolved.Entries),
	)
	plan := &Plan{Force: opts.Force}
	for _, entry := range resolved.Entries {
		if len(opts.OnlyIDs) > 0 && !containsID(opts.OnlyIDs, entry.ID) {
			continue
		}
		ep, err := e.planEntry(ctx, entry, resolved, opts)
		if err != nil {
			return nil, err
		}
		if ep.Drift {
			plan.Conflicts = append(plan.Conflicts, entry.ID)
		}
		plan.Entries = append(plan.Entries, ep)
	}
	return plan, nil
}

func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (e *Engine) planEntry(ctx context.Context, entry manifest.Entry, resolved *manifest.Resolved, opts Options) (EntryPlan, error) {
	ep := EntryPlan{Entry: entry}

	if entry.Requires.Admin && !e.Caps.Admin {
		ep.Skip = true
		ep.SkipReason = "requires admin/root"
		return ep, nil
	}
	if entry.Requires.DevMode && !e.Caps.DeveloperMode {
		ep.Skip = true
		ep.SkipReason = "requires Windows Developer Mode"
		return ep, nil
	}

	strategy, note := ChooseStrategy(entry.Link, entry.Kind, e.OS, e.Caps)
	if note != "" {
		ep.Notes = append(ep.Notes, note)
	}

	src := e.Repo.Join(entry.Source)
	if strategy == StrategyHardlink {
		same, err := e.sameVolume(ctx, src, entry.Target)
		if err != nil || !same {
			if err != nil {
				ep.Notes = append(ep.Notes, fmt.Sprintf("cannot verify that %s and %s share a volume (%v); copying instead", src, entry.Target, err))
			} else {
				ep.Notes = append(ep.Notes, fmt.Sprintf("hard links cannot span volumes (%s and %s are on different volumes); copying instead", src, entry.Target))
			}
			strategy = StrategyCopy
		}
	}
	e.log().Debug("apply: plan entry",
		"entry", entry.ID,
		"source", src.String(),
		"target", entry.Target.String(),
		"kind", entry.Kind,
		"strategy", string(strategy),
	)
	if entry.Kind == manifest.KindTree {
		return e.planTree(ctx, entry, src, strategy, opts, ep)
	}

	content, err := e.renderEntry(ctx, entry, resolved)
	if err != nil {
		return ep, err
	}
	actions, err := e.planPath(ctx, entry, entry.ID, entry.Target, src, content, entry.Mode, strategy, opts, &ep)
	if err != nil {
		return ep, err
	}
	ep.Actions = actions
	return ep, nil
}

func (e *Engine) planTree(ctx context.Context, entry manifest.Entry, src path.AbsPath, strategy Strategy, opts Options, ep EntryPlan) (EntryPlan, error) {
	if entry.Templated || entry.Encrypted {
		return ep, fmt.Errorf("dotfiles.%s: templated or encrypted trees are not supported", entry.ID)
	}
	info, err := e.FS.Lstat(ctx, src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ep, e.sourceMissing(entry)
		}
		return ep, fmt.Errorf("dotfiles.%s: source %s: %w", entry.ID, src, err)
	}
	if info.Kind != fs.KindDir {
		return ep, fmt.Errorf("dotfiles.%s: source %s is not a directory", entry.ID, src)
	}
	if strategy != StrategyCopy && strategy != StrategyHardlink {
		actions, err := e.planPath(ctx, entry, entry.ID, entry.Target, src, nil, entry.Mode, strategy, opts, &ep)
		ep.Actions = actions
		return ep, err
	}
	err = e.FS.WalkDir(ctx, src, func(p path.AbsPath, info fs.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := p.RelTo(src)
		if err != nil {
			return err
		}
		if rel == "." {
			targetDir := entry.Target
			if _, err := e.FS.Lstat(ctx, targetDir); errors.Is(err, os.ErrNotExist) {
				ep.Actions = append(ep.Actions, Action{Kind: ActionMkdir, EntryID: entry.ID, StateKey: entry.ID, Target: targetDir, Mode: 0o755})
			}
			return nil
		}
		target := entry.Target.Join(rel)
		stateKey := entry.ID + "::" + string(rel)
		switch info.Kind {
		case fs.KindDir:
			if _, err := e.FS.Lstat(ctx, target); errors.Is(err, os.ErrNotExist) {
				ep.Actions = append(ep.Actions, Action{Kind: ActionMkdir, EntryID: entry.ID, StateKey: stateKey, Target: target, Mode: 0o755})
			}
			return nil
		case fs.KindFile:
			data, err := e.FS.ReadFile(ctx, p)
			if err != nil {
				return err
			}
			mode := entry.Mode
			if mode == 0 {
				mode = 0o644
			}
			actions, err := e.planPath(ctx, entry, stateKey, target, p, data, mode, strategy, opts, &ep)
			ep.Actions = append(ep.Actions, actions...)
			return err
		default:
			ep.Notes = append(ep.Notes, "skipped non-regular file "+p.String())
			return nil
		}
	})
	return ep, err
}

func (e *Engine) sameVolume(ctx context.Context, a, b path.AbsPath) (bool, error) {
	ai, err := e.FS.VolumeInfo(ctx, a)
	if err != nil {
		return false, err
	}
	bi, err := e.FS.VolumeInfo(ctx, b)
	if err != nil {
		return false, err
	}
	return ai.Root == bi.Root, nil
}

func (e *Engine) dirNonEmpty(ctx context.Context, p path.AbsPath) (bool, error) {
	entries, err := e.FS.ReadDir(ctx, p)
	if err != nil {
		return false, err
	}
	return len(entries) > 0, nil
}

// skipBlockedDir records an actionable skip instead of letting the engine run
// a syscall that fails with a raw "directory not empty" and no hint.
func (e *Engine) skipBlockedDir(ctx context.Context, entry manifest.Entry, target path.AbsPath, actual fs.FileInfo, ep *EntryPlan) (bool, error) {
	if actual.Kind != fs.KindDir {
		return false, nil
	}
	nonEmpty, err := e.dirNonEmpty(ctx, target)
	if err != nil {
		return false, err
	}
	if !nonEmpty {
		return false, nil
	}
	ep.Skip = true
	ep.SkipReason = fmt.Sprintf("%s is a non-empty directory; move it aside or set link = \"copy\" for this entry, then run apply again", target)
	ep.Notes = append(ep.Notes, fmt.Sprintf(
		"move the directory aside (for example `mv %s %s.dotctl-old`) or set link = \"copy\" for this entry, then run apply again",
		target, target))
	return true, nil
}

// planPath plans one file or link target.
//
// The decision is always based on bytes on disk: the prepared source content is
// hashed and compared with the real target file. The state store is consulted
// only to describe drift, never to decide whether an update is needed.
func (e *Engine) planPath(ctx context.Context, entry manifest.Entry, stateKey string, target, linkTo path.AbsPath, content []byte, mode os.FileMode, strategy Strategy, opts Options, ep *EntryPlan) ([]Action, error) {
	actual, statErr := e.FS.Lstat(ctx, target)
	present := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	ep.Present = ep.Present || present

	var mkdirs []Action
	if !present {
		mkdirs = e.mkdirActions(ctx, target.Dir(), entry.ID, stateKey)
	}

	targetHash, sameContent, err := e.hashPair(ctx, entry, linkTo, target, content)
	if err != nil {
		return nil, err
	}

	switch strategy {
	case StrategySymlink, StrategyJunction:
		if present && actual.Kind == fs.KindSymlink && actual.Link.Equal(linkTo) {
			return nil, nil
		}
		if present {
			if skip, err := e.skipBlockedDir(ctx, entry, target, actual, ep); err != nil {
				return nil, err
			} else if skip {
				return nil, nil
			}
			if prev, ok := e.stateEntry(stateKey); ok && prev.Link != "" && actual.Kind == fs.KindSymlink && !actual.Link.Equal(path.AbsPath(prev.Link)) {
				ep.Drift = true
				ep.DriftNote = fmt.Sprintf("%s was replaced by a third party (link target %s)", target, actual.Link)
			}
			mkdirs = append(mkdirs, Action{Kind: ActionRemove, EntryID: entry.ID, StateKey: stateKey, Target: target, Reason: "replacing existing entry"})
		}
		kind := ActionSymlink
		if strategy == StrategyJunction {
			kind = ActionJunction
		}
		mkdirs = append(mkdirs, Action{Kind: kind, EntryID: entry.ID, StateKey: stateKey, Target: target, LinkTo: linkTo})
		return mkdirs, nil
	case StrategyHardlink:
		if present && actual.Kind == fs.KindFile && sameContent {
			return nil, nil
		}
		if same, err := e.sameVolume(ctx, linkTo, target); err == nil && !same {
			return nil, fmt.Errorf("dotfiles.%s: hard links cannot span volumes: %s and %s are on different volumes (hint: set link = \"copy\")", entry.ID, linkTo, target)
		}
		if present {
			if skip, err := e.skipBlockedDir(ctx, entry, target, actual, ep); err != nil {
				return nil, err
			} else if skip {
				return nil, nil
			}
			mkdirs = append(mkdirs, Action{Kind: ActionRemove, EntryID: entry.ID, StateKey: stateKey, Target: target, Reason: "replacing existing entry"})
		}
		mkdirs = append(mkdirs, Action{Kind: ActionHardlink, EntryID: entry.ID, StateKey: stateKey, Target: target, LinkTo: linkTo})
		return mkdirs, nil
	}

	// Copy.
	if present && actual.Kind == fs.KindFile {
		if sameContent {
			if !modeEqual(uint32(actual.Mode.Perm()), uint32(mode.Perm())) {
				return []Action{{Kind: ActionChmod, EntryID: entry.ID, StateKey: stateKey, Target: target, Mode: mode, OldMode: actual.Mode, Reason: "mode"}}, nil
			}
			return nil, nil
		}
		if prev, ok := e.stateEntry(stateKey); ok && prev.SHA256 != "" && targetHash != prev.SHA256 {
			ep.Drift = true
			ep.DriftNote = fmt.Sprintf("%s was modified by a third party since dotctl wrote it", target)
		}
		mkdirs = append(mkdirs, Action{Kind: ActionWrite, EntryID: entry.ID, StateKey: stateKey, Target: target, Content: content, Mode: mode, OldMode: actual.Mode, Reason: "update"})
		return mkdirs, nil
	}
	if present {
		// Directory or other object in the way.
		if skip, err := e.skipBlockedDir(ctx, entry, target, actual, ep); err != nil {
			return nil, err
		} else if skip {
			return nil, nil
		}
		mkdirs = append(mkdirs, Action{Kind: ActionRemove, EntryID: entry.ID, StateKey: stateKey, Target: target, Reason: "replacing " + actual.Kind.String()})
		mkdirs = append(mkdirs, Action{Kind: ActionWrite, EntryID: entry.ID, StateKey: stateKey, Target: target, Content: content, Mode: mode, Reason: "create"})
		return mkdirs, nil
	}
	mkdirs = append(mkdirs, Action{Kind: ActionWrite, EntryID: entry.ID, StateKey: stateKey, Target: target, Content: content, Mode: mode, Reason: "create"})
	return mkdirs, nil
}

// hashPair reads the prepared source bytes and the real target file, hashes
// both with SHA-256, and reports whether they are identical. It logs the
// absolute paths and both hashes at debug level. A stale state cache cannot
// influence the result because state is not an input here.
func (e *Engine) hashPair(ctx context.Context, entry manifest.Entry, source, target path.AbsPath, content []byte) (targetHash string, equal bool, err error) {
	sourceHash := Hash(content)
	info, statErr := e.FS.Lstat(ctx, target)
	switch {
	case statErr == nil && (info.Kind == fs.KindFile || info.Kind == fs.KindSymlink):
		data, readErr := e.FS.ReadFile(ctx, target)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				targetHash = "<dangling>"
				break
			}
			return "", false, readErr
		}
		targetHash = Hash(data)
	case statErr == nil && info.Kind == fs.KindDir:
		targetHash = "<directory>"
	case statErr != nil && errors.Is(statErr, os.ErrNotExist):
		targetHash = "<missing>"
	case statErr != nil:
		return "", false, statErr
	}
	equal = targetHash == sourceHash
	e.log().Debug("apply: compare source and target",
		"entry", entry.ID,
		"source", source.String(),
		"target", target.String(),
		"source_sha256", sourceHash,
		"target_sha256", targetHash,
		"equal", equal,
	)
	return targetHash, equal, nil
}

// mkdirActions returns mkdir actions for missing parent directories, leaf last.
func (e *Engine) mkdirActions(ctx context.Context, dir path.AbsPath, entryID, stateKey string) []Action {
	var missing []path.AbsPath
	cur := dir
	for {
		if _, err := e.FS.Lstat(ctx, cur); err == nil {
			break
		}
		if cur == "" || cur == "." {
			break
		}
		missing = append(missing, cur)
		parent := cur.Dir()
		if parent.Equal(cur) {
			break
		}
		cur = parent
	}
	var actions []Action
	for i := len(missing) - 1; i >= 0; i-- {
		actions = append(actions, Action{Kind: ActionMkdir, EntryID: entryID, StateKey: stateKey, Target: missing[i], Mode: 0o755, Reason: "create parent directory"})
	}
	return actions
}

func (e *Engine) stateEntry(key string) (EntryState, bool) {
	if e.State == nil {
		return EntryState{}, false
	}
	return e.State.Entry(key)
}

// renderEntry reads, decrypts, renders, and normalises an entry's content.
func (e *Engine) renderEntry(ctx context.Context, entry manifest.Entry, resolved *manifest.Resolved) ([]byte, error) {
	src := e.Repo.Join(entry.Source)
	data, err := e.FS.ReadFile(ctx, src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, e.sourceMissing(entry)
		}
		return nil, fmt.Errorf("dotfiles.%s: read source %s: %w", entry.ID, src, err)
	}
	if entry.Encrypted {
		if e.Crypto == nil {
			return nil, fmt.Errorf("dotfiles.%s: encrypted source but no secrets configuration", entry.ID)
		}
		data, err = e.Crypto.DecryptBytes(ctx, data)
		if err != nil {
			return nil, fmt.Errorf("dotfiles.%s: decrypt %s: %w", entry.ID, src, err)
		}
	}
	if entry.Templated {
		if e.Renderer == nil {
			return nil, fmt.Errorf("dotfiles.%s: templated source but no renderer", entry.ID)
		}
		data, err = e.Renderer.Render(ctx, entry.ID, data, e.templateData(resolved))
		if err != nil {
			return nil, err
		}
	}
	return NormalizeNewline(data, entry.Newline), nil
}

func (e *Engine) templateData(resolved *manifest.Resolved) template.Data {
	env := e.Env
	if env == nil {
		env = func(string) string { return "" }
	}
	secret := e.Vault
	if secret == nil {
		secret = func(name string) (string, error) {
			return "", fmt.Errorf("no vault configured, cannot resolve secret %q", name)
		}
	}
	return template.Data{
		OS:       e.OS,
		Arch:     e.Arch,
		Hostname: e.Host,
		User:     e.User,
		Home:     e.Home.String(),
		Profile:  e.Profile,
		Shell:    e.Shell,
		IsWSL:    e.IsWSL,
		Vars:     resolved.Vars,
		Env:      env,
		Secret:   secret,
	}
}
