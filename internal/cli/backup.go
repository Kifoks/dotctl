package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/apply"
)

func newBackupCmd(cfg *Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Inspect, restore, and prune backups",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "list",
			Short: "List snapshots",
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				b, err := cfg.backupStore(ctx)
				if err != nil {
					return err
				}
				list, err := b.List(ctx)
				if err != nil {
					return err
				}
				if cfg.JSON {
					return cfg.printJSON(list)
				}
				if len(list) == 0 {
					cfg.printf("no backups\n")
					return nil
				}
				for _, s := range list {
					cfg.printf("%s\n", s)
				}
				return nil
			},
		},
		&cobra.Command{
			Use:   "restore <id>",
			Short: "Restore a snapshot",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				b, err := cfg.backupStore(ctx)
				if err != nil {
					return err
				}
				if !cfg.confirm(ctx, fmt.Sprintf("Restore snapshot %s?", args[0])) {
					return exitErr(1, "aborted")
				}
				n, err := b.Restore(ctx, args[0])
				if err != nil {
					return err
				}
				cfg.printf("restored %d entries\n", n)
				return nil
			},
		},
		&cobra.Command{
			Use:   "prune",
			Short: "Delete old snapshots and unreferenced blobs",
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				b, err := cfg.backupStore(ctx)
				if err != nil {
					return err
				}
				keep := 10
				if r, err := cfg.resolveManifest(ctx); err == nil {
					keep = r.Settings.BackupKeep
				}
				n, err := b.Prune(ctx, keep)
				if err != nil {
					return err
				}
				cfg.printf("pruned %d snapshots (keeping %d)\n", n, keep)
				return nil
			},
		},
	)
	return cmd
}

func (c *Config) backupStore(ctx context.Context) (*apply.Backup, error) {
	dir, err := c.stateDir(ctx)
	if err != nil {
		return nil, err
	}
	return apply.NewBackup(c.realFSOr(), dir.Join("backups")), nil
}
