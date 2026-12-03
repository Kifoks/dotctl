package cli

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

// TestScriptsEndToEnd covers the [[scripts]] gate the way a user meets it:
// apply without --allow-scripts must not run anything, apply with it must run
// the hook, and run_onchange must suppress the second run.
func TestScriptsEndToEnd(t *testing.T) {
	shellName := "sh"
	if runtime.GOOS == "windows" {
		shellName = "powershell"
	}

	f := newEditFixture(t, "schema = 1\n")
	marker := f.root.Join(path.RelPath("marker.txt")).String()
	var runCmd string
	if runtime.GOOS == "windows" {
		runCmd = fmt.Sprintf("Set-Content -LiteralPath '%s' -Value ran", marker)
	} else {
		runCmd = fmt.Sprintf("printf ran > '%s'", marker)
	}
	body := fmt.Sprintf(`schema = 1

[[scripts]]
id = "marker"
shell = %q
run = %q
run_onchange = true
`, shellName, runCmd)
	if err := os.WriteFile(f.repo.Join("manifest.toml").Native(), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{Out: &f.out, Err: &f.errOut, In: strings.NewReader(""), Vars: map[string]string{}}

	// Without --allow-scripts nothing runs and the user is told how to allow it.
	if err := f.run(t, cfg, "apply", "--yes"); err != nil {
		t.Fatalf("apply without --allow-scripts: %v\n%s", err, f.errOut.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("apply ran a [[scripts]] hook without --allow-scripts")
	}
	if !strings.Contains(f.errOut.String(), "--allow-scripts") {
		t.Errorf("warning does not mention --allow-scripts: %q", f.errOut.String())
	}

	// With --allow-scripts the hook runs.
	f.out.Reset()
	f.errOut.Reset()
	if err := f.run(t, cfg, "apply", "--yes", "--allow-scripts"); err != nil {
		t.Fatalf("apply --allow-scripts: %v\n%s", err, f.errOut.String())
	}
	if got := mustReadFile(t, marker); !strings.Contains(string(got), "ran") {
		t.Fatalf("marker = %q, want the script to have written it", got)
	}

	// run_onchange: a second apply must leave a manually changed marker alone.
	if err := os.WriteFile(marker, []byte("manual"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.out.Reset()
	f.errOut.Reset()
	if err := f.run(t, cfg, "apply", "--yes", "--allow-scripts"); err != nil {
		t.Fatalf("second apply: %v\n%s", err, f.errOut.String())
	}
	if got := mustReadFile(t, marker); string(got) != "manual" {
		t.Fatalf("marker = %q, want run_onchange to skip the unchanged script", got)
	}
}
