package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
)

// runShell executes a manifest script with argv only (never a shell string on
// the Go side; the shell receives the command as data).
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
