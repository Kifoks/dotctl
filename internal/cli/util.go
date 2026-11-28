package cli

import (
	"github.com/dotctl/dotctl/internal/apply"
)

// diffText is a small wrapper around apply.UnifiedDiff used by commands that
// preview manifest rewrites.
func diffText(name, oldText, newText string) (string, bool) {
	return apply.UnifiedDiff("a/"+name, "b/"+name, []byte(oldText), []byte(newText))
}
