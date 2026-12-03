package manifest

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite golden files")

// TestManifestEncodeGolden pins the canonical TOML produced by Encode.
func TestManifestEncodeGolden(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "golden", "manifest")
	input := filepath.Join(dir, "basic.toml")
	golden := filepath.Join(dir, "basic.golden.toml")

	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	m, err := Parse(data)
	if err != nil {
		t.Fatalf("parse input: %v", err)
	}
	out, err := Encode(m)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if *updateGolden {
		if err := os.WriteFile(golden, out, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if string(out) != string(want) {
		t.Fatalf("Encode output differs from %s\n--- got ---\n%s\n--- want ---\n%s", golden, out, want)
	}
}
