package apply

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateDiffGolden = flag.Bool("update-diff-golden", false, "rewrite diff golden files")

// TestUnifiedDiffGolden pins the line-based diff format that both `diff` and
// `apply --dry-run` print.
func TestUnifiedDiffGolden(t *testing.T) {
	golden := filepath.Join("..", "..", "testdata", "golden", "diff", "basic.golden.txt")
	old := []byte("alpha\nbravo\ncharlie\ndelta\necho\nfoxtrot\ngolf\nhotel\n")
	new := []byte("alpha\nbravo\nCHARLIE\ndelta\necho\nfoxtrot\ngolf\nHOTEL\n")

	got, binary := UnifiedDiff("a/.config/app.conf", "b/.config/app.conf", old, new)
	if binary {
		t.Fatal("UnifiedDiff classified text input as binary")
	}
	if *updateDiffGolden {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if got != string(want) {
		t.Fatalf("diff differs from %s\n--- got ---\n%s\n--- want ---\n%s", golden, got, want)
	}
}
