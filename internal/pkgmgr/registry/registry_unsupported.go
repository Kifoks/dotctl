//go:build !linux && !windows

package registry

import (
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// New builds an empty registry on unsupported systems.
func New(ex pkgmgr.Execer, _ platform.Distro) pkgmgr.Registry {
	return newRegistry(nil)
}
