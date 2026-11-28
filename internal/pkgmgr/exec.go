package pkgmgr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Execer abstracts process execution so adapters are testable without CLIs.
// Commands are always argv slices, never shell strings.
type Execer interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) (stdout, stderr []byte, err error)
	LookPath(name string) (string, error)
}

// RealExec executes real processes.
type RealExec struct{}

// Run implements Execer.
func (RealExec) Run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out.Bytes(), errBuf.Bytes(), ctxErr
	}
	return out.Bytes(), errBuf.Bytes(), err
}

// LookPath implements Execer.
func (RealExec) LookPath(name string) (string, error) { return exec.LookPath(name) }

// commandError formats a failed invocation with truncated, scrubbed output.
func commandError(name string, args []string, stdout, stderr []byte, err error) error {
	msg := strings.TrimSpace(string(stderr))
	if msg == "" {
		msg = strings.TrimSpace(string(stdout))
	}
	msg = truncate(msg, 2000)
	cmdline := strings.Join(append([]string{name}, args...), " ")
	return fmt.Errorf("%s failed: %w: %s", truncate(cmdline, 300), err, msg)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// versionOf runs "<name> --version" and returns the first line.
func versionOf(ctx context.Context, ex Execer, name string) (string, error) {
	out, stderr, err := ex.Run(ctx, "", nil, name, "--version")
	if err != nil {
		return "", commandError(name, []string{"--version"}, out, stderr, err)
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		line = strings.TrimSpace(string(stderr))
	}
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return line, nil
}
