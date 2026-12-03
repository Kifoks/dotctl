package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/tui"
	"github.com/dotctl/dotctl/internal/version"
)

func (c *Config) printJSON(v any) error {
	enc := json.NewEncoder(c.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newVersionCmd(cfg *Config) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cfg.JSON {
				return cfg.printJSON(map[string]string{
					"version": version.Version,
					"commit":  version.Commit,
					"date":    version.Date,
					"os":      string(cfg.platform().OS()),
					"arch":    string(cfg.platform().Arch()),
				})
			}
			if cfg.ui().Plain() {
				_, _ = fmt.Fprintln(cfg.Out, version.String())
				_, _ = fmt.Fprintf(cfg.Out, "os=%s arch=%s\n", cfg.platform().OS(), cfg.platform().Arch())
				return nil
			}
			cfg.title("dotctl")
			cfg.printf("%s\n", cfg.styles().Strong(tui.KindAccent, version.String()))
			cfg.infof("os=%s arch=%s", cfg.platform().OS(), cfg.platform().Arch())
			return nil
		},
	}
}

func newCompletionCmd(root *cobra.Command, cfg *Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion [bash|zsh|fish|powershell]",
		Short: "Generate shell completion scripts",
		Long: "Generate a completion script for the given shell.\n\n" +
			"  bash:       source <(dotctl completion bash)\n" +
			"  zsh:        dotctl completion zsh > \"${fpath[1]}/_dotctl\"\n" +
			"  fish:       dotctl completion fish > ~/.config/fish/completions/dotctl.fish\n" +
			"  powershell: dotctl completion powershell | Out-String | Invoke-Expression",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return root.GenBashCompletion(cfg.Out)
			case "zsh":
				return root.GenZshCompletion(cfg.Out)
			case "fish":
				return root.GenFishCompletion(cfg.Out, true)
			case "powershell":
				return root.GenPowerShellCompletionWithDesc(cfg.Out)
			default:
				return hintExit(2, "choose bash, zsh, fish, or powershell",
					"unsupported shell %q", args[0])
			}
		},
	}
	return cmd
}
