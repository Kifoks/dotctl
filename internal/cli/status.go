package cli

import (
	"sort"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/apply"
)

func newStatusCmd(cfg *Config) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Report drift between the manifest and this machine",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r, err := cfg.resolveManifest(ctx)
			if err != nil {
				return err
			}
			eng, _, err := cfg.engine(ctx, r, secretsRequired(r))
			if err != nil {
				return err
			}
			dir, err := cfg.stateDir(ctx)
			if err != nil {
				return err
			}
			store, err := apply.OpenStateReadOnly(ctx, cfg.realFSOr(), dir)
			if err != nil {
				cfg.warn("state file %s cannot be used (%v); continuing without it, so drift may be reported as MODIFIED instead of CONFLICT", dir.Join("state.json"), err)
			} else {
				eng.State = store
			}
			plan, err := eng.Plan(ctx, r, apply.Options{
				Force: cfg.Force, OnConflict: r.Settings.OnConflict,
			})
			if err != nil {
				return err
			}

			var changed, upToDate, skipped []string
			for _, ep := range plan.Entries {
				switch {
				case ep.Skip:
					skipped = append(skipped, ep.Entry.ID)
				case len(ep.Actions) > 0:
					changed = append(changed, ep.Entry.ID)
				default:
					upToDate = append(upToDate, ep.Entry.ID)
				}
			}
			sort.Strings(changed)
			sort.Strings(upToDate)
			sort.Strings(skipped)

			if cfg.JSON {
				return cfg.printJSON(map[string]any{
					"profile":    r.Profile,
					"entries":    len(plan.Entries),
					"changed":    changed,
					"up_to_date": upToDate,
					"skipped":    skipped,
					"conflicts":  plan.Conflicts,
					"packages":   r.ManagerNames(),
				})
			}

			cfg.title("dotctl status")
			cfg.printf("profile: %s\n", r.Profile)
			cfg.printf("entries: %d (%d up to date, %d need changes)\n",
				len(plan.Entries), len(upToDate), len(changed))
			if table := cfg.statusTable(plan); table != "" {
				cfg.printf("\n%s\n", table)
			}
			if len(plan.Conflicts) > 0 {
				cfg.warn("%d conflicted entries; rerun apply with --force or --keep", len(plan.Conflicts))
			}
			if len(r.Packages) > 0 {
				cfg.printf("packages: %v\n", r.ManagerNames())
			}
			return nil
		},
	}
}
