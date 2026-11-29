package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"

	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/tui"
)

func doctorTempDir(t *testing.T) path.AbsPath {
	t.Helper()
	p, err := path.Expand(path.ExtPath(filepath.ToSlash(t.TempDir())), path.Env{Lookup: os.LookupEnv})
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	return p
}

func TestDoctorRuntimeSectionReportsGoVersion(t *testing.T) {
	payload := map[string]any{}
	section := runtimeSection(context.Background(), &Config{}, payload)
	if len(section.rows) != 1 || section.rows[0].check != "Go runtime" {
		t.Fatalf("unexpected runtime section: %+v", section)
	}
	info, ok := payload["runtime"].(map[string]any)
	if !ok || info["go"] == "" {
		t.Fatalf("runtime payload = %#v", payload["runtime"])
	}
}

func TestDoctorStateWritabilityProbe(t *testing.T) {
	dir := doctorTempDir(t).Join("state")
	// A diagnostic must not create the state directory itself.
	if err := os.MkdirAll(dir.Native(), 0o700); err != nil {
		t.Fatal(err)
	}
	row := writabilityRow(context.Background(), &Config{}, dir)
	if row.kind != tui.KindSuccess {
		t.Fatalf("writability row = %+v", row)
	}
	entries, err := os.ReadDir(dir.Native())
	if err != nil {
		t.Fatalf("read state dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("doctor left probe files behind: %v", entries)
	}
}

func TestDoctorWritabilityDoesNotCreateStateDir(t *testing.T) {
	dir := doctorTempDir(t).Join("state")
	row := writabilityRow(context.Background(), &Config{}, dir)
	if row.kind != tui.KindInfo {
		t.Fatalf("writability row = %+v, want info for a missing dir", row)
	}
	if _, err := os.Stat(dir.Native()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("doctor created %s (err=%v)", dir, err)
	}
}

func TestDoctorStateLockFreeAndHeld(t *testing.T) {
	dir := doctorTempDir(t)
	if err := os.MkdirAll(dir.Native(), 0o700); err != nil {
		t.Fatal(err)
	}
	row, locked := stateLockRow(context.Background(), dir)
	if locked || row.kind != tui.KindSuccess {
		t.Fatalf("free lock row = %+v locked=%v", row, locked)
	}

	held := flock.New(dir.Join("state.lock").Native())
	ok, err := held.TryLock()
	if err != nil || !ok {
		t.Fatalf("hold lock: ok=%v err=%v", ok, err)
	}
	defer func() { _ = held.Unlock() }()

	row, locked = stateLockRow(context.Background(), dir)
	if !locked || row.status != badgeWarn {
		t.Fatalf("held lock row = %+v locked=%v", row, locked)
	}
}
