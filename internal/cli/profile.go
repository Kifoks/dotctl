package cli

import (
	"sort"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/manifest"
)

func newProfileCmd(cfg *Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Inspect and select profiles",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List profiles",
			RunE: func(cmd *cobra.Command, args []string) error {
				m, err := cfg.loadManifest(cmd.Context())
				if err != nil {
					return err
				}
				active := m.EffectiveProfile(cfg.Profile)
				names := make([]string, 0, len(m.Profiles))
				for name := range m.Profiles {
					names = append(names, name)
				}
				sort.Strings(names)
				if cfg.JSON {
					return cfg.printJSON(map[string]any{"default": m.DefaultProfile, "active": active, "profiles": names})
				}
				for _, name := range names {
					marker := " "
					if name == active {
						marker = "*"
					}
					cfg.printf("%s %s\n", marker, name)
				}
				if len(names) == 0 {
					cfg.printf("(no profiles defined)\n")
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "use <name>",
			Short: "Set the default profile in the manifest",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				m, err := cfg.loadManifest(ctx)
				if err != nil {
					return err
				}
				name := args[0]
				if _, ok := m.Profiles[name]; !ok {
					return exitErr(2, "profile %q does not exist", name)
				}
				m.DefaultProfile = name
				p, err := cfg.manifestPath(ctx)
				if err != nil {
					return err
				}
				if err := manifest.Save(ctx, cfg.fsys, p, m); err != nil {
					return err
				}
				cfg.printf("default profile: %s\n", name)
				return nil
			},
		},
	)
	return cmd
}
