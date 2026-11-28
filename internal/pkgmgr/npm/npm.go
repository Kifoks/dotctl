// Package npm adapts `npm install -g`.
package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the npm adapter.
type Manager struct{ ex pkgmgr.Execer }

// New returns an npm adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "npm" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Linux, platform.Windows} }

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name()}
	path, err := m.ex.LookPath("npm")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "npm not found in PATH"
		r.Remediation = "install Node.js (which provides npm) to use [packages.npm]"
		return r
	}
	r.CLIPath = path
	if out, _, err := m.ex.Run(ctx, "", nil, "npm", "--version"); err == nil {
		r.Version = strings.TrimSpace(string(out))
	}
	r.State = pkgmgr.Available
	return r
}

// Installed parses `npm ls -g --depth=0 --json`.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "npm", "ls", "-g", "--depth=0", "--json")
	if err != nil && len(out) == 0 {
		return nil, pkgmgr.CommandError("npm ls -g", nil, out, stderr, err)
	}
	var payload struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if jerr := json.Unmarshal(out, &payload); jerr != nil {
		return nil, fmt.Errorf("npm: parse `npm ls -g --json`: %w", jerr)
	}
	pkgs := make([]pkgmgr.InstalledPackage, 0, len(payload.Dependencies))
	for name, dep := range payload.Dependencies {
		pkgs = append(pkgs, pkgmgr.InstalledPackage{Name: name, Version: dep.Version, Source: "npm"})
	}
	return pkgs, nil
}

// Install runs `npm install -g`.
func (m *Manager) Install(ctx context.Context, specs []pkgmgr.Spec, opts pkgmgr.InstallOptions) ([]pkgmgr.Result, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	if opts.DryRun {
		return pkgmgr.PlannedAll(specs), nil
	}
	installed, err := m.Installed(ctx)
	if err != nil {
		return pkgmgr.FailedAll(specs, err), err
	}
	results, todo := pkgmgr.FilterPresent(specs, installed)
	for _, spec := range todo {
		target := spec.Name
		if spec.Version != "" {
			target += "@" + spec.Version
		}
		pkgmgr.Emit(opts, m.Name(), "installing %s", spec.Name)
		out, stderr, runErr := m.ex.Run(ctx, "", nil, "npm", "install", "-g", target)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if runErr != nil {
			res.Status = pkgmgr.Failed
			res.Err = pkgmgr.CommandError("npm install -g", []string{target}, out, stderr, runErr)
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
		}
		results = append(results, res)
	}
	return results, nil
}
