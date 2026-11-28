// Package choco adapts Chocolatey (stretch goal, Windows only).
package choco

import (
	"context"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the Chocolatey adapter.
type Manager struct{ ex pkgmgr.Execer }

// New returns a Chocolatey adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "choco" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Windows} }

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name(), OS: platform.Windows}
	path, err := m.ex.LookPath("choco")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "choco not found in PATH"
		r.Remediation = "install Chocolatey (https://chocolatey.org) to use [packages.choco]"
		return r
	}
	r.CLIPath = path
	if out, _, err := m.ex.Run(ctx, "", nil, "choco", "--version"); err == nil {
		r.Version = strings.TrimSpace(string(out))
	}
	r.State = pkgmgr.Available
	return r
}

// Installed parses `choco list --local-only -r`.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "choco", "list", "--local-only", "-r")
	if err != nil {
		return nil, pkgmgr.CommandError("choco list", nil, out, stderr, err)
	}
	var pkgs []pkgmgr.InstalledPackage
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, version, _ := strings.Cut(line, "|")
		if name == "" {
			continue
		}
		pkgs = append(pkgs, pkgmgr.InstalledPackage{Name: name, Version: version, Source: "choco"})
	}
	return pkgs, nil
}

// Install runs `choco install -y`; Chocolatey requires elevation.
func (m *Manager) Install(ctx context.Context, specs []pkgmgr.Spec, opts pkgmgr.InstallOptions) ([]pkgmgr.Result, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	if opts.DryRun {
		return pkgmgr.PlannedAll(specs), nil
	}
	if !opts.Elevated {
		return pkgmgr.FailedAll(specs, pkgmgr.ErrUnsupported), nil
	}
	installed, err := m.Installed(ctx)
	if err != nil {
		return pkgmgr.FailedAll(specs, err), err
	}
	results, todo := pkgmgr.FilterPresent(specs, installed)
	for _, spec := range todo {
		args := []string{"install", "-y"}
		if spec.Version != "" {
			args = append(args, "--version", spec.Version)
		}
		args = append(args, spec.Name)
		pkgmgr.Emit(opts, m.Name(), "installing %s", spec.Name)
		out, stderr, runErr := m.ex.Run(ctx, "", nil, "choco", args...)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if runErr != nil {
			res.Status = pkgmgr.Failed
			res.Err = pkgmgr.CommandError("choco install", args, out, stderr, runErr)
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
		}
		results = append(results, res)
	}
	return results, nil
}
