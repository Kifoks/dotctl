//go:build linux

package platform

import "os"

// isAdmin reports whether the process runs as root.
func isAdmin() bool { return os.Geteuid() == 0 }

// developerMode is a Windows-only concept.
func developerMode() bool { return false }
