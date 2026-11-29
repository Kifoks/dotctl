package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestCompletionGeneratesForEveryShell(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if err := runCLI(t, []string{"completion", shell}, &out, &errOut, ""); err != nil {
				t.Fatalf("completion %s: %v\n%s", shell, err, errOut.String())
			}
			if out.Len() == 0 {
				t.Fatalf("completion %s produced no output", shell)
			}
			if !strings.Contains(out.String(), "dotctl") {
				t.Errorf("completion %s does not mention dotctl", shell)
			}
		})
	}
}

func TestCompletionRejectsUnknownShell(t *testing.T) {
	var out, errOut bytes.Buffer
	err := runCLI(t, []string{"completion", "tcsh"}, &out, &errOut, "")
	if code := exitCode(err); code != 2 {
		t.Fatalf("exit code = %d, want 2 (%v)", code, err)
	}
	if !strings.Contains(err.Error(), "hint") && !strings.Contains(userError(err), "hint") {
		t.Errorf("error %q has no hint", userError(err))
	}
}

func TestHelpListsNewCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := runCLI(t, []string{"--help"}, &out, &errOut, ""); err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"validate", "diff", "completion", "doctor", "apply", "scan"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help output missing %q:\n%s", want, out.String())
		}
	}
}
