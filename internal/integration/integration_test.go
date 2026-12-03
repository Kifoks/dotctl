//go:build integration

// Package integration runs dotctl inside disposable Linux containers. Run it
// with `go test -tags integration ./internal/integration` on a host with Docker.
package integration

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

const manifestBody = `schema = 1

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig"
target = "/work/home/.gitconfig"
link = "copy"
mode = "0644"
`

// TestApplyInsideUbuntuContainer builds the static Linux binary, mounts a
// temporary repository into an Ubuntu container, and runs validate + apply.
func TestApplyInsideUbuntuContainer(t *testing.T) {
	testcontainers.SkipIfProviderIsNotHealthy(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dir := t.TempDir()
	buildDotctl(t, dir)

	writeFixture(t, dir)

	image := os.Getenv("DOTCTL_INTEGRATION_IMAGE")
	if image == "" {
		image = "ubuntu:24.04"
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:  image,
			Cmd:    []string{"sleep", "infinity"},
			Mounts: testcontainers.Mounts(testcontainers.BindMount(dir, "/work")),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start container: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	code, out := execIn(t, ctx, container, "/work/dotctl", "validate", "--repo", "/work/repo", "--no-color")
	if code != 0 {
		t.Fatalf("validate exited %d:\n%s", code, out)
	}

	code, out = execIn(t, ctx, container, "/work/dotctl", "apply", "--repo", "/work/repo",
		"--state-dir", "/work/state", "--yes", "--no-color")
	if code != 0 {
		t.Fatalf("apply exited %d:\n%s", code, out)
	}

	code, out = execIn(t, ctx, container, "cat", "/work/home/.gitconfig")
	if code != 0 {
		t.Fatalf("cat target exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "name = Container") {
		t.Fatalf("target content = %q", out)
	}
}

// TestAptUnavailableOnFedora is the negative package-manager case: on a
// non-Debian image the apt adapter must report itself unavailable rather than
// pretending to install. It only runs when the matrix supplies a Fedora image.
func TestAptUnavailableOnFedora(t *testing.T) {
	image := os.Getenv("DOTCTL_INTEGRATION_IMAGE")
	if !strings.Contains(image, "fedora") {
		t.Skip("only meaningful on the Fedora matrix entry")
	}
	testcontainers.SkipIfProviderIsNotHealthy(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	dir := t.TempDir()
	buildDotctl(t, dir)
	writeFixture(t, dir)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:  image,
			Cmd:    []string{"sleep", "infinity"},
			Mounts: testcontainers.Mounts(testcontainers.BindMount(dir, "/work")),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start container: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	code, out := execIn(t, ctx, container, "/work/dotctl", "doctor", "--json",
		"--repo", "/work/repo", "--no-color")
	if code != 0 {
		t.Fatalf("doctor exited %d:\n%s", code, out)
	}
	var payload struct {
		Managers []struct {
			Manager string `json:"manager"`
			State   string `json:"state"`
		} `json:"package_managers"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("decode doctor JSON: %v\n%s", err, out)
	}
	for _, m := range payload.Managers {
		if m.Manager == "apt" && m.State == "available" {
			t.Fatalf("apt reported available on %s: %s", image, out)
		}
	}
}

func buildDotctl(t *testing.T, dir string) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(dir, "dotctl"), "./cmd/dotctl")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build Linux binary: %v\n%s", err, out)
	}
}

func writeFixture(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"repo/git", "home", "state"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "repo", "manifest.toml"), []byte(manifestBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "repo", "git", "gitconfig"),
		[]byte("[user]\n\tname = Container\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func execIn(t *testing.T, ctx context.Context, c testcontainers.Container, cmd ...string) (int, string) {
	t.Helper()
	code, r, err := c.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("exec %v: %v", cmd, err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read exec output %v: %v", cmd, err)
	}
	return code, string(out)
}
