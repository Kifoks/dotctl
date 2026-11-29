package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/scan"
)

func newScanCmd(cfg *Config) *cobra.Command {
	var write, review, includePrivate, adopt bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Detect configs and package managers, propose a manifest",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScan(cmd.Context(), cfg, write, review, includePrivate, adopt)
		},
	}
	cmd.Flags().BoolVar(&write, "write", false, "write the merged manifest (backs up the old one)")
	cmd.Flags().BoolVar(&review, "review", false, "print a diff instead of the full manifest")
	cmd.Flags().BoolVar(&includePrivate, "include-private-keys", false, "propose SSH private keys (encrypted)")
	cmd.Flags().BoolVar(&adopt, "adopt", false, "copy discovered files into the repo and replace them with links (implies --write)")
	return cmd
}

func runScan(ctx context.Context, cfg *Config, write, review, includePrivate, adopt bool) error {
	if adopt {
		// Adopting without publishing the manifest would copy files that
		// nothing references, so --adopt implies --write.
		write = true
	}
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()

	// Locate the manifest, tolerating its absence (first scan in an empty dir).
	existing, mPath, err := cfg.loadManifestOptional(ctx, cwd, home)
	if err != nil {
		return err
	}

	scanCfg := manifest.ScanConfig{
		Include:  []string{"git", "shell", "editor", "ssh", "terminal"},
		MaxDepth: 3,
	}
	if existing != nil && existing.Scan != nil {
		scanCfg = *existing.Scan
	}
	if includePrivate {
		scanCfg.IncludePrivateKeys = true
	}

	scanner := scan.New()
	var res scan.Result
	runDetectors := func(ctx context.Context) error {
		result, scanErr := scanner.Run(ctx, scan.Env{
			Platform: cfg.platform(),
			FS:       cfg.fsys,
			Home:     home,
			Cfg:      scanCfg,
		})
		if scanErr != nil {
			return scanErr
		}
		result.Managers = scan.DetectManagers(ctx, cfg.registry(ctx))
		res = result
		return nil
	}
	ids := scanner.SupportedIDs(cfg.platform().OS())
	prog := cfg.newProgress("Scanning", len(ids))
	if prog.Enabled() {
		scanner.Progress = func(index, total int, detector string) {
			prog.Update(index, detector)
		}
		err = runDetectors(ctx)
		prog.Finish()
	} else {
		err = cfg.ui().Spinner(ctx, "Scanning system for configs and package managers...", runDetectors)
	}
	if err != nil {
		return hint(exitErr(1, "scan: %v", err),
			"check the paths reported above, or pass --offline to skip package managers")
	}

	merged := scan.Merge(existing, res, cfg.platform().OS(), home)
	data, err := manifest.Encode(merged)
	if err != nil {
		return exitErr(2, "%v", err)
	}

	// Adopt before writing the manifest, so a manifest is only published for
	// sources that were actually considered.
	var adoptResult scan.AdoptResult
	var adoptErr error
	if write && adopt {
		caps, err := cfg.platform().Caps(ctx)
		if err != nil {
			return exitErr(1, "scan: detect link capabilities: %v", err)
		}
		adoptResult, adoptErr = scan.Adopt(ctx, scan.AdoptConfig{
			FS:           cfg.fsys,
			Repo:         cfg.repo,
			OS:           cfg.platform().OS(),
			Caps:         caps,
			LinkStrategy: merged.EffectiveSettings().LinkStrategy,
			Force:        cfg.Force,
			BackupDir:    cfg.repo.Join(".dotctl/backups"),
			Candidates:   res.Candidates,
			Entries:      merged.Dotfiles,
		})
	}

	if write {
		if existing != nil {
			old, err := cfg.fsys.ReadFile(ctx, mPath)
			if err == nil {
				if werr := cfg.fsys.WriteFile(ctx, mPath.Dir().Join(manifest.FileName+".bak"), old,
					fs.WriteOptions{Mode: 0o644, Overwrite: true}); werr != nil {
					cfg.warn("scan: backup manifest: %v", werr)
				}
			}
		}
		if err := cfg.fsys.WriteFile(ctx, mPath, data, fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
			return hint(exitErr(1, "write manifest: %v", err), "check that the repository directory is writable")
		}
	}

	// A manifest written without adoption references repository sources that do
	// not exist yet. Say so now instead of letting `apply` fail later.
	if write && !adopt {
		for _, d := range merged.Dotfiles {
			if d.Kind == manifest.KindTree || d.Encrypted || d.Templated {
				continue
			}
			src := path.RelPath(strings.ReplaceAll(d.Source, `\`, "/"))
			if !src.Valid() {
				continue
			}
			ok, err := fs.Exists(ctx, cfg.fsys, cfg.repo.Join(src))
			if err != nil || ok {
				continue
			}
			cfg.warn("source %s is missing in the repo; rerun with --adopt to copy it in", d.Source)
		}
	}

	if cfg.JSON {
		payload := map[string]any{
			"candidates": res.Candidates,
			"managers":   res.Managers,
			"warnings":   res.Warnings,
			"manifest":   string(data),
		}
		if write && adopt {
			payload["adoption"] = adoptionJSON(adoptResult)
		}
		if err := cfg.printJSON(payload); err != nil {
			return err
		}
	} else {
		switch {
		case write:
			cfg.successf("wrote %s", mPath)
			if adopt {
				printAdoption(cfg, adoptResult)
			}
			cfg.printf("%s", cfg.colorizeDiffText(scan.Review(existing, merged)))
		case review:
			oldText := ""
			if existing != nil {
				oldText = string(mustEncode(existing))
			}
			diff, _ := diffText(mPath.String(), oldText, string(data))
			cfg.printf("%s", cfg.colorizeDiffText(diff))
		default:
			if len(res.Warnings) > 0 {
				for _, w := range res.Warnings {
					cfg.warn("%s", w)
				}
			}
			cfg.printf("%s\n", data)
		}
	}

	if !write {
		if cfg.ui().Fancy {
			if table := cfg.candidateTable(res); table != "" {
				cfg.printf("\n%s\n", table)
			}
		} else {
			cfg.printf("%s", candidateSummary(res))
		}
	}
	if adoptErr != nil {
		return hint(exitErr(1, "scan: adopt: %v", adoptErr),
			"check that the discovered files are readable and the repo is writable")
	}
	return nil
}

// adoptionJSON renders the adoption report for --json.
func adoptionJSON(r scan.AdoptResult) map[string]any {
	adopted := make([]map[string]any, 0, len(r.Adopted))
	for _, a := range r.Adopted {
		adopted = append(adopted, map[string]any{
			"id": a.ID, "source": string(a.Source),
			"target": a.Target.String(), "strategy": a.Strategy,
		})
	}
	skipped := make([]map[string]any, 0, len(r.Skipped))
	for _, s := range r.Skipped {
		skipped = append(skipped, map[string]any{
			"id": s.ID, "target": s.Target.String(), "reason": s.Reason,
		})
	}
	return map[string]any{
		"adopted":   adopted,
		"skipped":   skipped,
		"backup_id": r.BackupID,
	}
}

// printAdoption reports what `scan --adopt` copied and link-replaced.
func printAdoption(cfg *Config, r scan.AdoptResult) {
	if table := cfg.adoptionTable(r); table != "" {
		cfg.printf("\n%s\n", table)
	}
	for _, s := range r.Skipped {
		cfg.warn("not adopted %s: %s", s.Target, s.Reason)
	}
	if r.BackupID != "" {
		cfg.infof("backup %s", r.BackupID)
	}
}

// loadManifestOptional finds the repo/manifest without failing when absent.
func (c *Config) loadManifestOptional(ctx context.Context, cwd string, home path.AbsPath) (*manifest.Manifest, path.AbsPath, error) {
	if c.RepoFlag != "" {
		repo, err := path.Expand(path.ExtPath(c.RepoFlag), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return nil, "", err
		}
		c.repo = repo
	} else {
		start, err := path.Expand(path.ExtPath(cwd), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return nil, "", err
		}
		if root, err := manifest.FindRoot(ctx, c.fsys, start); err == nil {
			c.repo = root
		} else if errors.Is(err, manifest.ErrNotFound) {
			c.repo = start
		} else {
			return nil, "", err
		}
	}
	p := manifest.DefaultPath(c.repo)
	m, err := manifest.Load(ctx, c.fsys, p)
	if err != nil {
		if errors.Is(err, manifest.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, p, nil
		}
		return nil, p, hint(exitErr(2, "%v", err),
			"fix manifest.toml, then run `dotctl validate`; scan did not write anything")
	}
	c.manifest = m
	return m, p, nil
}

func candidateSummary(res scan.Result) string {
	var managed, unmanaged int
	for _, c := range res.Candidates {
		if c.Managed {
			managed++
		} else {
			unmanaged++
		}
	}
	var b string
	b += fmt.Sprintf("\n%d configs detected (%d proposed, %d reported only)\n", len(res.Candidates), managed, unmanaged)
	var avail []string
	for _, m := range res.Managers {
		if m.Usable() {
			avail = append(avail, m.Manager+" "+m.Version)
		}
	}
	sort.Strings(avail)
	if len(avail) > 0 {
		b += "package managers: " + fmt.Sprint(avail) + "\n"
	}
	for _, c := range res.Candidates {
		if !c.Managed {
			b += fmt.Sprintf("  not proposed: %s (%s)\n", c.Target, c.Note)
		}
	}
	return b
}

func mustEncode(m *manifest.Manifest) []byte {
	data, err := manifest.Encode(m)
	if err != nil {
		return nil
	}
	return data
}
