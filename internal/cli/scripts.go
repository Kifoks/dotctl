package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
)

// runShell executes a manifest script as shell code. Trust boundary: manifests
// and their [[scripts]] are trusted input; running them requires --allow-scripts
// (see runScripts). The command string is interpreted by the chosen shell, so
// only manifests from trusted sources should be applied with --allow-scripts.
func runShell(ctx context.Context, shell, command, dir string, out, errOut io.Writer) error {
	var name string
	var args []string
	switch shell {
	case "", "auto":
		if runtime.GOOS == "windows" {
			name, args = "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", command}
		} else {
			name, args = "sh", []string{"-c", command}
		}
	case "sh", "bash", "zsh":
		name, args = shell, []string{"-c", command}
	case "pwsh", "powershell":
		name, args = shell, []string{"-NoProfile", "-NonInteractive", "-Command", command}
	default:
		return fmt.Errorf("unsupported shell %q", shell)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = errOut
	return cmd.Run()
}
