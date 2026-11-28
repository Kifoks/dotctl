// Package version holds build-time version metadata.
package version

import "fmt"

// These values are overridden at build time with -ldflags.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String renders a single-line version banner.
func String() string {
	return fmt.Sprintf("dotctl %s (commit %s, built %s)", Version, Commit, Date)
}
