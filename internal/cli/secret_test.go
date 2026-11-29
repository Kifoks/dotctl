package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

func TestReadSecretValueFromStdinTrimsNewline(t *testing.T) {
	cfg := &Config{In: strings.NewReader("s3cret\n")}
	got, err := readSecretValue(context.Background(), cfg, "", "", true)
	if err != nil {
		t.Fatalf("readSecretValue: %v", err)
	}
	if got != "s3cret" {
		t.Errorf("value = %q, want %q", got, "s3cret")
	}
}

func TestReadSecretValueRejectsMultipleSources(t *testing.T) {
	cfg := &Config{In: strings.NewReader("x\n")}
	if _, err := readSecretValue(context.Background(), cfg, "value", "", true); err == nil {
		t.Fatal("expected an error when both --value and --stdin are given")
	}
}

func TestReadSecretValueRequiresSomeSource(t *testing.T) {
	cfg := &Config{In: strings.NewReader("")}
	if _, err := readSecretValue(context.Background(), cfg, "", "", false); err == nil {
		t.Fatal("expected an error with no value source")
	}
}

func TestReadSecretValueExpandsValueFilePath(t *testing.T) {
	home, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	target := home.Join(".token")
	if err := os.WriteFile(target.Native(), []byte("tok-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{home: home}
	got, err := readSecretValue(context.Background(), cfg, "", "~/.token", false)
	if err != nil {
		t.Fatalf("readSecretValue: %v", err)
	}
	if got != "tok-from-file" {
		t.Errorf("value = %q, want the file contents", got)
	}
	t.Setenv("DOTCTL_TEST_TOKEN_FILE", target.Native())
	got, err = readSecretValue(context.Background(), cfg, "", "${DOTCTL_TEST_TOKEN_FILE}", false)
	if err != nil {
		t.Fatalf("readSecretValue with ${VAR}: %v", err)
	}
	if got != "tok-from-file" {
		t.Errorf("value = %q, want the file contents from the expanded path", got)
	}
}
