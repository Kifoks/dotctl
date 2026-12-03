package cli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

func newManifestCmd(cfg *Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "manifest",
		Short: "Inspect and normalise the manifest",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "validate",
			Short: "Validate manifest.toml",
			RunE: func(cmd *cobra.Command, args []string) error {
				m, err := cfg.loadManifest(cmd.Context())
				if err != nil {
					return err
				}
				if _, err := cfg.resolveManifest(cmd.Context()); err != nil {
					return err
				}
				if cfg.JSON {
					return cfg.printJSON(map[string]any{
						"ok":       true,
						"dotfiles": len(m.Dotfiles),
						"profiles": len(m.Profiles),
					})
				}
				cfg.successf("ok: %d dotfiles, %d profiles, %d package managers",
					len(m.Dotfiles), len(m.Profiles), len(m.Packages))
				return nil
			},
		},
		&cobra.Command{
			Use:   "migrate",
			Short: "Upgrade manifest.toml to the current schema",
			Long: "Rewrite manifest.toml in the schema this dotctl understands.\n\n" +
				"A manifest without a schema declaration is treated as schema 0; the\n" +
				"deprecated profiles.*.vars map is merged into variables. The previous\n" +
				"file is kept as manifest.toml.bak. Use --dry-run to print the result.",
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				p, err := cfg.manifestPath(ctx)
				if err != nil {
					return err
				}
				raw, err := cfg.fsys.ReadFile(ctx, p)
				if err != nil {
					return exitErr(2, "read %s: %v", p, err)
				}
				out, report, err := manifest.Migrate(raw)
				if err != nil {
					return exitErr(2, "%v", err)
				}
				if !report.Changed {
					cfg.successf("%s: %s", p, report.Describe())
					return nil
				}
				if cfg.DryRun {
					cfg.infof("%s: %s", p, report.Describe())
					_, err := cfg.Out.Write(out)
					return err
				}
				mode := os.FileMode(0o644)
				if info, statErr := cfg.fsys.Lstat(ctx, p); statErr == nil && info.Mode.Perm() != 0 {
					mode = info.Mode.Perm()
				}
				bak := p.Dir().Join(path.RelPath(manifest.FileName + ".bak"))
				if err := cfg.fsys.WriteFile(ctx, bak, raw, fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
					return exitErr(1, "back up %s: %v", p, err)
				}
				if err := cfg.fsys.WriteFile(ctx, p, out, fs.WriteOptions{Mode: mode, Overwrite: true}); err != nil {
					return exitErr(1, "write %s: %v", p, err)
				}
				cfg.successf("%s: %s (backup: %s)", p, report.Describe(), bak)
				return nil
			},
		},
		&cobra.Command{
			Use:   "fmt",
			Short: "Rewrite manifest.toml in canonical form",
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				m, err := cfg.loadManifest(ctx)
				if err != nil {
					return err
				}
				p, err := cfg.manifestPath(ctx)
				if err != nil {
					return err
				}
				data, err := manifest.Encode(m)
				if err != nil {
					return exitErr(2, "%v", err)
				}
				if cfg.DryRun {
					_, err := cfg.Out.Write(data)
					return err
				}
				old, err := cfg.fsys.ReadFile(ctx, p)
				if err == nil && string(old) == string(data) {
					cfg.successf("%s already canonical", p)
					return nil
				}
				if err := manifest.Save(ctx, cfg.fsys, p, m); err != nil {
					return err
				}
				cfg.successf("rewrote %s", p)
				return nil
			},
		},
	)
	return cmd
}
