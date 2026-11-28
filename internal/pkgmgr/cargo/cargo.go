// Package cargo adapts `cargo install`.
package cargo

import (
	"context"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the cargo adapter.
type Manager struct{ ex pkgmgr.Execer }

// New returns a cargo adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "cargo" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Linux, platform.Windows} }

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name()}
	path, err := m.ex.LookPath("cargo")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "cargo not found in PATH"
		r.Remediation = "install Rust (https://rustup.rs) to use [packages.cargo]"
		return r
	}
	r.CLIPath = path
	if out, _, err := m.ex.Run(ctx, "", nil, "cargo", "--version"); err == nil {
		r.Version = strings.TrimSpace(string(out))
	}
	r.State = pkgmgr.Available
	return r
}

// Installed parses `cargo install --list`.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "cargo", "install", "--list")
	if err != nil {
		return nil, pkgmgr.CommandError("cargo install --list", nil, out, stderr, err)
	}
	var pkgs []pkgmgr.InstalledPackage
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue // indented binary list
		}
		line = strings.TrimSuffix(strings.TrimSpace(line), ":")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pkgs = append(pkgs, pkgmgr.InstalledPackage{
			Name: fields[0], Version: fields[1], Source: "cargo",
		})
	}
	return pkgs, nil
}

// Install runs `cargo install --locked`.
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
		args := []string{"install", "--locked"}
		target := spec.Name
		if spec.Version != "" {
			args = append(args, "--version", spec.Version)
		}
		args = append(args, target)
		pkgmgr.Emit(opts, m.Name(), "installing %s", spec.Name)
		out, stderr, runErr := m.ex.Run(ctx, "", nil, "cargo", args...)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if runErr != nil {
			res.Status = pkgmgr.Failed
			res.Err = pkgmgr.CommandError("cargo install", args, out, stderr, runErr)
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
		}
		results = append(results, res)
	}
	return results, nil
}
