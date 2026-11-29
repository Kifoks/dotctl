package cli

import (
	"testing"

	"github.com/dotctl/dotctl/internal/pkgmgr"
)

func TestRequiredSpecNamesSkipsOptional(t *testing.T) {
	specs := []pkgmgr.Spec{
		{Name: "required"},
		{Name: "nice-to-have", Optional: true},
	}
	got := requiredSpecNames(specs)
	if len(got) != 1 || got[0] != "required" {
		t.Fatalf("requiredSpecNames = %v, want [required]", got)
	}
}
