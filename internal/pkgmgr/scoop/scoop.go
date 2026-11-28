// Package scoop adapts the Scoop package manager.
package scoop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the scoop adapter.
type Manager struct{ ex pkgmgr.Execer }

// New returns a scoop adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "scoop" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Windows} }

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name(), OS: platform.Windows}
	path, err := m.ex.LookPath("scoop")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "scoop not found in PATH"
		r.Remediation = "install Scoop (https://scoop.sh) to use [packages.scoop]"
		return r
	}
	r.CLIPath = path
	out, stderr, err := m.ex.Run(ctx, "", nil, "scoop", "--version")
	if err != nil {
		r.State = pkgmgr.Broken
		r.Reason = "scoop --version failed: " + strings.TrimSpace(string(stderr))
		r.Remediation = "check the PowerShell execution policy and run `scoop --version`"
		return r
	}
	r.Version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	r.State = pkgmgr.Available
	return r
}

type exportDoc struct {
	Apps []struct {
		Name    string `json:"Name"`
		Version string `json:"Version"`
		Source  string `json:"Source"`
	} `json:"apps"`
}

// Installed parses `scoop export`.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "scoop", "export")
	if err != nil {
		if strings.Contains(strings.ToLower(string(stderr)), "bucket") {
			return nil, fmt.Errorf("scoop: bucket setup incomplete: %w: %s", err, strings.TrimSpace(string(stderr)))
		}
		return nil, pkgmgr.CommandError("scoop export", nil, out, stderr, err)
	}
	var doc exportDoc
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("scoop: parse `scoop export`: %w", err)
	}
	pkgs := make([]pkgmgr.InstalledPackage, 0, len(doc.Apps))
	for _, app := range doc.Apps {
		pkgs = append(pkgs, pkgmgr.InstalledPackage{Name: app.Name, Version: app.Version, Source: app.Source})
	}
	return pkgs, nil
}

// Install runs `scoop install`.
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
		out, stderr, runErr := m.ex.Run(ctx, "", nil, "scoop", "install", target)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if runErr != nil {
			res.Status = pkgmgr.Failed
			res.Err = pkgmgr.CommandError("scoop install", []string{target}, out, stderr, runErr)
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
		}
		results = append(results, res)
	}
	return results, nil
}
