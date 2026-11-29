package cli

import (
	"sort"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/tui"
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
				if cfg.ui().Fancy && len(names) > 0 {
					rows := make([][]string, 0, len(names))
					kinds := make([]tui.Kind, 0, len(names))
					for _, name := range names {
						status := ""
						kind := tui.KindMuted
						if name == active {
							status, kind = "[ ACTIVE ]", tui.KindSuccess
						}
						rows = append(rows, []string{name, status})
						kinds = append(kinds, kind)
					}
					cfg.title("dotctl profiles")
					cfg.printf("%s\n", cfg.ui().RenderTable(tui.TableSpec{
						Headers: []string{"PROFILE", "STATUS"},
						Rows:    rows,
						Kinds:   map[int][]tui.Kind{1: kinds},
					}))
					return nil
				}
				for _, name := range names {
					marker := " "
					if name == active {
						marker = "*"
					}
					cfg.printf("%s %s\n", marker, name)
				}
				if len(names) == 0 {
					cfg.infof("(no profiles defined)")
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
					return hintExit(2, "run `dotctl profile list` to see the available profiles",
						"profile %q does not exist", name)
				}
				m.DefaultProfile = name
				p, err := cfg.manifestPath(ctx)
				if err != nil {
					return err
				}
				if err := manifest.Save(ctx, cfg.fsys, p, m); err != nil {
					return err
				}
				cfg.successf("default profile: %s", name)
				return nil
			},
		},
	)
	return cmd
}
