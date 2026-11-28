// Package registry assembles the package manager adapters for the current
// operating system.
//
// It lives outside package pkgmgr so adapters can import pkgmgr (for the
// interface and shared helpers) without an import cycle.
package registry

import (
	"context"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

type registry struct {
	managers []pkgmgr.Manager
	byName   map[string]pkgmgr.Manager
}

func newRegistry(managers []pkgmgr.Manager) *registry {
	r := &registry{managers: managers, byName: make(map[string]pkgmgr.Manager, len(managers))}
	for _, m := range managers {
		r.byName[strings.ToLower(m.Name())] = m
	}
	return r
}

// For returns the adapters usable on the given OS.
func (r *registry) For(os platform.OS) []pkgmgr.Manager {
	var out []pkgmgr.Manager
	for _, m := range r.managers {
		for _, supported := range m.SupportedOS() {
			if supported == os {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

// Get returns the adapter by name. Unknown-but-known-to-dotctl managers get a
// synthetic adapter that reports UnsupportedOS, so a shared manifest never
// fails on the other platform.
func (r *registry) Get(name string) (pkgmgr.Manager, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if m, ok := r.byName[key]; ok {
		return m, true
	}
	if pkgmgr.KnownManager(key) {
		return unavailable{name: key}, true
	}
	return nil, false
}

// unavailable is a manager that exists in the schema but has no adapter on
// this OS.
type unavailable struct{ name string }

func (u unavailable) Name() string               { return u.name }
func (u unavailable) SupportedOS() []platform.OS { return nil }
func (u unavailable) Installed(_ context.Context) ([]pkgmgr.InstalledPackage, error) {
	return nil, pkgmgr.ErrUnsupported
}
func (u unavailable) Probe(_ context.Context) pkgmgr.AvailabilityReport {
	return pkgmgr.AvailabilityReport{
		Manager:     u.name,
		State:       pkgmgr.UnsupportedOS,
		Reason:      "no " + u.name + " adapter for this operating system",
		Remediation: "remove [packages." + u.name + "] or run on a supported OS",
	}
}
func (u unavailable) Install(_ context.Context, specs []pkgmgr.Spec, _ pkgmgr.InstallOptions) ([]pkgmgr.Result, error) {
	return pkgmgr.SkipAll(specs, "no "+u.name+" adapter for this operating system"), nil
}
