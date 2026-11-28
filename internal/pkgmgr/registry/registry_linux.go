//go:build linux

package registry

import (
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/pkgmgr/apt"
	"github.com/dotctl/dotctl/internal/pkgmgr/cargo"
	"github.com/dotctl/dotctl/internal/pkgmgr/npm"
	"github.com/dotctl/dotctl/internal/platform"
)

// New builds the Linux registry. APT is registered only on Debian-family
// systems; everywhere else `[packages.apt]` degrades to unsupported-os.
func New(ex pkgmgr.Execer, distro platform.Distro) pkgmgr.Registry {
	managers := []pkgmgr.Manager{
		cargo.New(ex),
		npm.New(ex),
	}
	if distro.Family == "debian" {
		managers = append([]pkgmgr.Manager{apt.New(ex)}, managers...)
	}
	return newRegistry(managers)
}
