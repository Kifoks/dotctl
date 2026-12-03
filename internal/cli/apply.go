package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
)

type applyFlags struct {
	check        bool
	skipPackages bool
	keep         bool
	only         []string
	diffOnly     bool
	adoptMissing bool
}

func newApplyCmd(cfg *Config) *cobra.Command {
	f := &applyFlags{}
	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Converge this machine to the manifest",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runApply(cmd.Context(), cfg, f)
		},
	}
	cmd.Flags().BoolVar(&f.check, "check", false, "exit 1 when changes are pending")
	cmd.Flags().BoolVar(&f.skipPackages, "skip-packages", false, "do not query or install packages")
	cmd.Flags().BoolVar(&f.keep, "keep", false, "keep local changes instead of aborting on drift")
	cmd.Flags().StringSliceVar(&f.only, "only", nil, "only plan these entry ids")
	_ = cmd.RegisterFlagCompletionFunc("only", entryIDCompletion(cfg))
	cmd.Flags().BoolVar(&f.adoptMissing, "adopt-missing", false,
		"copy a missing repository source from its system target before planning")
	return cmd
}

func newDiffCmd(cfg *Config) *cobra.Command {
	f := &applyFlags{diffOnly: true}
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Show what apply would change (apply --dry-run)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runApply(cmd.Context(), cfg, f)
		},
	}
	cmd.Flags().BoolVar(&f.skipPackages, "skip-packages", false, "do not query packages")
	cmd.Flags().StringSliceVar(&f.only, "only", nil, "only plan these entry ids")
	_ = cmd.RegisterFlagCompletionFunc("only", entryIDCompletion(cfg))
	return cmd
}

// emptyManifestHint explains why apply did nothing when no entry resolved.
// A manifest created by `init` has no [[dotfiles]]; without entries there is
// nothing to hash or compare.
const emptyManifestHint = "manifest defines no dotfiles, so there was nothing to compare; run `dotctl scan --write --adopt` or add entries with `dotctl add <file>`"

func runApply(ctx context.Context, cfg *Config, f *applyFlags) error {
	// --check is a dry run that reports through the exit code; it must never
	// write, including on the first apply.
	dry := cfg.DryRun || f.diffOnly || f.check
	r, err := cfg.resolveManifest(ctx)
	if err != nil {
		return err
	}
	needSecrets := secretsRequired(r)
	eng, _, err := cfg.engine(ctx, r, needSecrets)
	if err != nil {
		return err
	}

	// Import repository sources named by the manifest but absent from the
	// repo. This only copies system -> repo; the normal plan still decides
	// what to change on the system.
	var adopted []apply.AdoptedSource
	if f.adoptMissing {
		var warns []string
		adopted, warns, err = eng.AdoptMissing(ctx, r, f.only)
		if err != nil {
			return hint(exitErr(1, "%v", err),
				"check that the system target is readable and the repo is writable")
		}
		for _, w := range warns {
			cfg.warn("%s", w)
		}
		if !cfg.JSON {
			for _, a := range adopted {
				if dry {
					cfg.infof("would adopt %s <- %s", a.Source, a.Target)
				} else {
					cfg.infof("adopted %s <- %s", a.Source, a.Target)
				}
			}
		}
	}

	dir, err := cfg.stateDir(ctx)
	if err != nil {
		return err
	}

	// A filter that matches nothing is not the same as an empty manifest; say
	// which one happened.
	emptyPlanHint := emptyManifestHint
	if len(f.only) > 0 {
		emptyPlanHint = fmt.Sprintf("no entries match --only %s; run `dotctl status` to list entry ids",
			strings.Join(f.only, ", "))
	}

	// The very first apply has no state to compare against, so dotctl shows a
	// dry-run preview and asks before writing anything. A missing state file is
	// the only signal available without changing the state schema.
	firstRun := false
	if !dry {
		if ok, statErr := fs.Exists(ctx, cfg.realFSOr(), dir.Join("state.json")); statErr == nil && !ok {
			firstRun = true
		}
	}

	var store *apply.Store
	if dry {
		if ro, err := apply.OpenStateReadOnly(ctx, cfg.fsys, dir); err == nil {
			eng.State = ro
		}
	} else {
		store, err = apply.OpenState(ctx, cfg.fsys, dir)
		if err != nil {
			if errors.Is(err, apply.ErrLocked) {
				return hint(exitErr(1, "%v", err), "wait for the other dotctl process, then retry")
			}
			return hint(exitErr(1, "%v", err),
				"check that the state directory is writable, or pass --state-dir PATH")
		}
		defer func() { _ = store.Close() }()
		eng.State = store
		eng.Backup = apply.NewBackup(cfg.fsys, dir.Join("backups"))
	}

	opts := apply.Options{
		Force:      cfg.Force,
		OnConflict: r.Settings.OnConflict,
		OnlyIDs:    f.only,
		DryRun:     dry,
		Strict:     r.Settings.StrictPackages,
	}
	if f.keep {
		opts.OnConflict = manifest.ConflictKeep
	}
	plan, err := eng.Plan(ctx, r, opts)
	if err != nil {
		return hint(exitErr(1, "%v", err),
			"run `dotctl validate` to check the manifest, then retry")
	}
	diffs, err := eng.Diff(ctx, plan)
	if err != nil {
		return err
	}

	if dry {
		if cfg.JSON {
			payload := map[string]any{
				"profile":   r.Profile,
				"dry_run":   true,
				"entries":   len(plan.Entries),
				"changed":   plan.Changed(),
				"conflicts": plan.Conflicts,
				"adopted":   adoptedJSON(adopted),
				"files":     diffJSON(diffs),
			}
			if len(plan.Entries) == 0 {
				payload["warning"] = emptyPlanHint
			}
			if err := cfg.printJSON(payload); err != nil {
				return err
			}
		} else {
			if !cfg.Quiet {
				cfg.printf("%s", cfg.renderPlanNotes(plan))
				cfg.printf("%s", cfg.renderDiff(diffs))
			}
			if len(plan.Entries) == 0 {
				cfg.warn("%s", emptyPlanHint)
			} else {
				summary := fmt.Sprintf("%d of %d entries need changes.", plan.Changed(), len(plan.Entries))
				if plan.Changed() == 0 {
					cfg.successf("%s", summary)
				} else {
					cfg.infof("%s", summary)
				}
			}
		}
		if len(plan.Conflicts) > 0 {
			cfg.warn("drift in %s; rerun with --force to overwrite", strings.Join(plan.Conflicts, ", "))
			return &ExitError{Code: 3, Err: fmt.Errorf("%d conflicted entries", len(plan.Conflicts))}
		}
		if f.check && plan.Changed() > 0 {
			return &ExitError{Code: 1, Err: fmt.Errorf("%d entries need changes", plan.Changed())}
		}
		return nil
	}

	switch {
	case len(plan.Entries) == 0:
		cfg.warn("%s", emptyPlanHint)
	case plan.Changed() == 0:
		cfg.successf("Already up to date.")
	default:
		if firstRun && !cfg.JSON {
			cfg.infof("First apply: no state found. This is a preview; confirm to write these changes.")
		}
		if !cfg.Quiet || firstRun {
			cfg.printf("%s", cfg.renderPlanNotes(plan))
			cfg.printf("%s", cfg.renderDiff(diffs))
			if table := cfg.pendingTable(plan); table != "" {
				cfg.printf("\n%s\n\n", table)
			}
		}
		proceed := false
		if firstRun {
			proceed = cfg.confirmFirstApply(ctx, "Apply these changes?")
		} else {
			proceed = cfg.confirm(ctx, "Apply these changes?")
		}
		if !proceed {
			return &ExitError{Code: 1, Err: errors.New("aborted by user")}
		}
	}

	progress := cfg.newProgress("Applying", len(plan.Entries))
	if progress.Enabled() {
		opts.OnProgress = func(index, total int, entryID string, target path.AbsPath) {
			progress.Update(index, entryID+" ("+cfg.shortPath(target)+")")
		}
	}
	report, applyErr := eng.Apply(ctx, plan, opts)
	progress.Finish()
	cfg.printReport(report)
	if applyErr != nil && len(report.Errors) == 0 {
		return hint(exitErr(1, "%v", applyErr), "rerun with -v for the underlying error")
	}

	pkgFailed := []string{}
	if !f.skipPackages && len(r.Packages) > 0 {
		var err error
		pkgFailed, err = cfg.applyPackages(ctx, r, store)
		if err != nil {
			return err
		}
	}

	if err := cfg.runScripts(ctx, r, store); err != nil {
		return err
	}

	code := 0
	if len(report.Failed) > 0 || len(report.Errors) > 0 {
		code = 1
	}
	if len(report.Conflicts) > 0 {
		code = 3
	}
	if len(pkgFailed) > 0 && r.Settings.StrictPackages {
		code = 4
	}
	if code != 0 {
		return &ExitError{Code: code, Err: fmt.Errorf("apply finished with problems (see above)")}
	}
	return nil
}

// adoptedJSON renders sources imported from the system for --json.
func adoptedJSON(items []apply.AdoptedSource) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, a := range items {
		out = append(out, map[string]any{
			"entry_id": a.EntryID,
			"source":   a.Source.String(),
			"target":   a.Target.String(),
		})
	}
	return out
}

func secretsRequired(r *manifest.Resolved) bool {
	if len(r.Secrets.Recipients) > 0 || r.Secrets.Passphrase || r.Secrets.Vault != "" {
		return true
	}
	for _, e := range r.Entries {
		if e.Encrypted {
			return true
		}
	}
	return false
}

// applyPackages installs the resolved package set.
func (c *Config) applyPackages(ctx context.Context, r *manifest.Resolved, store *apply.Store) ([]string, error) {
	reg := c.registry(ctx)
	var failed []string
	recorded := false
	names := make([]string, 0, len(r.Packages))
	for name := range r.Packages {
		names = append(names, name)
	}
	sort.Strings(names)

	timeout, err := r.Settings.PackageTimeoutDuration()
	if err != nil {
		return nil, hint(exitErr(2, "%v", err),
			`set settings.package_timeout to a Go duration such as "15m"`)
	}
	for _, name := range names {
		group := r.Packages[name]
		specs := specsOf(group)
		if len(specs) == 0 {
			continue
		}
		m, ok := reg.Get(name)
		if !ok {
			c.warn("packages.%s: unknown package manager; skipped", name)
			failed = append(failed, requiredSpecNames(specs)...)
			c.warnOptionalSkipped(name, specs, "unknown package manager")
			continue
		}
		if c.Offline {
			c.warn("packages.%s: --offline set; skipped %d packages", name, len(specs))
			continue
		}
		rep := m.Probe(ctx)
		if !rep.Usable() {
			c.warn("packages.%s: %s (%s); skipped %d packages", name, rep.State, rep.Reason, len(specs))
			failed = append(failed, requiredSpecNames(specs)...)
			c.warnOptionalSkipped(name, specs, fmt.Sprintf("package manager unavailable: %s", rep.State))
			continue
		}
		var results []pkgmgr.Result
		label := fmt.Sprintf("Installing %d package(s) with %s", len(specs), name)
		prog := c.newProgress(label, len(specs))
		install := func(ctx context.Context) error {
			var installErr error
			done := 0
			results, installErr = m.Install(ctx, specs, pkgmgr.InstallOptions{
				DryRun:   false,
				Elevated: rep.Elevated,
				Timeout:  timeout,
				OnEvent: func(e pkgmgr.Event) {
					c.log.Info(e.Manager, "msg", e.Message)
					if prog.Enabled() {
						done++
						prog.Update(done, e.Message)
					}
				},
			})
			return installErr
		}
		if prog.Enabled() {
			err = install(ctx)
			prog.Update(len(results), "")
			prog.Finish()
		} else {
			err = c.ui().Spinner(ctx, label+"...", install)
		}
		if err != nil {
			c.warn("packages.%s: %v", name, err)
		}
		for _, res := range results {
			switch res.Status {
			case pkgmgr.Installed:
				c.successf("installed %s/%s", name, res.Spec.Name)
				if store != nil {
					store.RecordPackage(name, res.Spec.Name, res.Version)
					recorded = true
				}
			case pkgmgr.AlreadyPresent:
				c.log.Debug("already present", "manager", name, "package", res.Spec.Name)
				if store != nil && res.Version != "" {
					store.RecordPackage(name, res.Spec.Name, res.Version)
					recorded = true
				}
			case pkgmgr.Failed:
				if res.Spec.Optional {
					c.warn("optional package %s/%s could not be installed: %v", name, res.Spec.Name, res.Err)
					continue
				}
				failed = append(failed, name+"/"+res.Spec.Name)
				c.warn("failed to install %s/%s: %v", name, res.Spec.Name, res.Err)
			case pkgmgr.Skipped:
				if res.Spec.Optional {
					c.warn("optional package %s/%s skipped: %v", name, res.Spec.Name, res.Err)
					continue
				}
				failed = append(failed, name+"/"+res.Spec.Name)
				c.warn("skipped %s/%s: %v", name, res.Spec.Name, res.Err)
			}
		}
	}
	if recorded && store != nil {
		if err := store.Save(ctx); err != nil {
			return failed, err
		}
	}
	return failed, nil
}

func specsOf(group manifest.PackageGroup) []pkgmgr.Spec {
	specs := make([]pkgmgr.Spec, 0, len(group.Packages)+len(group.Specs))
	for _, name := range group.Packages {
		specs = append(specs, pkgmgr.Spec{Name: name})
	}
	for _, s := range group.Specs {
		specs = append(specs, pkgmgr.Spec{
			Name: s.Name, Version: s.Version, Optional: s.Optional,
			Profiles: s.Profiles, InstallArgs: s.InstallArgs,
		})
	}
	return specs
}

// requiredSpecNames lists packages that are not optional: only those count as
// failures when the manager is unavailable. Optional packages degrade to a
// warning and keep the exit code at 0 (ARCHITECTURE.md invariant 5).
func requiredSpecNames(specs []pkgmgr.Spec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		if s.Optional {
			continue
		}
		out = append(out, s.Name)
	}
	return out
}

// warnOptionalSkipped reports optional packages that were not attempted.
func (c *Config) warnOptionalSkipped(manager string, specs []pkgmgr.Spec, reason string) {
	for _, s := range specs {
		if s.Optional {
			c.warn("packages.%s: optional %s skipped: %s", manager, s.Name, reason)
		}
	}
}

// runScripts executes post-apply hooks, honouring --allow-scripts.
func (c *Config) runScripts(ctx context.Context, r *manifest.Resolved, store *apply.Store) error {
	if len(r.Scripts) == 0 {
		return nil
	}
	if !c.AllowScripts {
		c.warn("%d scripts declared; pass --allow-scripts to run them", len(r.Scripts))
		return nil
	}
	for _, s := range r.Scripts {
		hash := apply.Hash([]byte(s.Run))
		if s.RunOnChange && store != nil {
			if prev, ok := store.State().Scripts[s.ID]; ok && prev == hash {
				continue
			}
		}
		c.infof("script: %s", s.ID)
		if err := runShell(ctx, s.Shell, s.Run, c.repo.Native(), c.Out, c.Err); err != nil {
			return exitErr(1, "script %s: %v", s.ID, err)
		}
		if store != nil {
			store.State().Scripts[s.ID] = hash
			if err := store.Save(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}
