package fs

import (
	"os"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

func TestProbeDirAvoidsSampleDirectories(t *testing.T) {
	dir, err := os.MkdirTemp("", "dotctl-voltest-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sample := path.AbsPath(cleanNative(dir))
	root := volumeRoot(sample)

	probe, cleanup := probeDir(root)
	defer cleanup()
	if probe == "" {
		t.Skip("no writable probe anchor on this volume")
	}
	if got := volumeRoot(path.AbsPath(cleanNative(probe))); got != root {
		t.Errorf("probe dir %s is on volume %s, want %s", probe, got, root)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("probe wrote into the sampled directory: %v", entries)
	}
}
