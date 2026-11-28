//go:build windows

package registry

import (
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/pkgmgr/cargo"
	"github.com/dotctl/dotctl/internal/pkgmgr/choco"
	"github.com/dotctl/dotctl/internal/pkgmgr/npm"
	"github.com/dotctl/dotctl/internal/pkgmgr/scoop"
	"github.com/dotctl/dotctl/internal/pkgmgr/winget"
	"github.com/dotctl/dotctl/internal/platform"
)

// New builds the Windows registry.
func New(ex pkgmgr.Execer, _ platform.Distro) pkgmgr.Registry {
	managers := []pkgmgr.Manager{
		winget.New(ex),
		scoop.New(ex),
		cargo.New(ex),
		npm.New(ex),
		choco.New(ex),
	}
	return newRegistry(managers)
}
