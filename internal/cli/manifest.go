package cli

import (
	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/manifest"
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
