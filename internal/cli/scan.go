package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/scan"
)

func newScanCmd(cfg *Config) *cobra.Command {
	var write, review, includePrivate bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Detect configs and package managers, propose a manifest",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScan(cmd.Context(), cfg, write, review, includePrivate)
		},
	}
	cmd.Flags().BoolVar(&write, "write", false, "write the merged manifest (backs up the old one)")
	cmd.Flags().BoolVar(&review, "review", false, "print a diff instead of the full manifest")
	cmd.Flags().BoolVar(&includePrivate, "include-private-keys", false, "propose SSH private keys (encrypted)")
	return cmd
}

func runScan(ctx context.Context, cfg *Config, write, review, includePrivate bool) error {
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
	res, err := scanner.Run(ctx, scan.Env{
		Platform: cfg.platform(),
		FS:       cfg.fsys,
		Home:     home,
		Cfg:      scanCfg,
	})
	if err != nil {
		return exitErr(1, "scan: %v", err)
	}
	res.Managers = scan.DetectManagers(ctx, cfg.registry(ctx))

	merged := scan.Merge(existing, res, cfg.platform().OS(), home)
	data, err := manifest.Encode(merged)
	if err != nil {
		return exitErr(2, "%v", err)
	}

	if cfg.JSON {
		if err := cfg.printJSON(map[string]any{
			"candidates": res.Candidates,
			"managers":   res.Managers,
			"warnings":   res.Warnings,
			"manifest":   string(data),
		}); err != nil {
			return err
		}
		if !write {
			return nil
		}
	}

	if write {
		if existing != nil {
			old, err := cfg.fsys.ReadFile(ctx, mPath)
			if err == nil {
				_ = cfg.fsys.WriteFile(ctx, mPath.Dir().Join(manifest.FileName+".bak"), old,
					fs.WriteOptions{Mode: 0o644, Overwrite: true})
			}
		}
		if err := cfg.fsys.WriteFile(ctx, mPath, data, fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
			return exitErr(1, "write manifest: %v", err)
		}
		cfg.printf("wrote %s\n", mPath)
		cfg.printf("%s", scan.Review(existing, merged))
	} else if review {
		oldText := ""
		if existing != nil {
			oldText = string(mustEncode(existing))
		}
		diff, _ := diffText(mPath.String(), oldText, string(data))
		cfg.printf("%s", diff)
	} else {
		if len(res.Warnings) > 0 {
			for _, w := range res.Warnings {
				cfg.warn("%s", w)
			}
		}
		cfg.printf("%s\n", data)
	}

	if !write {
		cfg.printf("%s", candidateSummary(res))
	}
	return nil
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
		return nil, p, exitErr(2, "%v", err)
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
