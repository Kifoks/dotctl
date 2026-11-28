// Package winget adapts the Windows Package Manager (winget).
package winget

import (
	"context"
	"regexp"
	"strings"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the winget adapter.
type Manager struct{ ex pkgmgr.Execer }

// New returns a winget adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "winget" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Windows} }

// idPattern matches winget's dotted package identifiers.
var idPattern = regexp.MustCompile(`\b([A-Za-z0-9][A-Za-z0-9._+-]*\.[A-Za-z0-9][A-Za-z0-9._+-]*)\b`)

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name(), OS: platform.Windows}
	path, err := m.ex.LookPath("winget")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "winget not found in PATH (App Installer is missing or the App Execution Alias is disabled)"
		r.Remediation = "install App Installer from the Microsoft Store, then run `winget --version`"
		return r
	}
	r.CLIPath = path
	out, stderr, verr := m.ex.Run(ctx, "", nil, "winget", "--version")
	if verr != nil {
		r.State = pkgmgr.Broken
		r.Reason = strings.TrimSpace(string(stderr))
		r.Remediation = "run `winget --version` in a terminal to see the underlying error"
		return r
	}
	r.Version = strings.TrimSpace(string(out))
	r.State = pkgmgr.Available
	return r
}

// Installed parses `winget list` by extracting package identifiers. Names can
// contain spaces, so only dotted identifier-shaped tokens are collected.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "winget", "list",
		"--accept-source-agreements", "--disable-interactivity")
	if err != nil && len(out) == 0 {
		return nil, pkgmgr.CommandError("winget list", nil, out, stderr, err)
	}
	seen := map[string]bool{}
	var pkgs []pkgmgr.InstalledPackage
	for _, match := range idPattern.FindAllStringSubmatch(string(out), -1) {
		id := match[1]
		if seen[strings.ToLower(id)] {
			continue
		}
		seen[strings.ToLower(id)] = true
		pkgs = append(pkgs, pkgmgr.InstalledPackage{Name: id, Source: "winget"})
	}
	return pkgs, nil
}

// isInstalled checks one package id exactly, which is more reliable than
// parsing the table.
func (m *Manager) isInstalled(ctx context.Context, id string) bool {
	out, _, err := m.ex.Run(ctx, "", nil, "winget", "list", "--id", id, "--exact",
		"--accept-source-agreements", "--disable-interactivity")
	return err == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(id))
}

// Install runs `winget install` with exact ids and silent prompts.
func (m *Manager) Install(ctx context.Context, specs []pkgmgr.Spec, opts pkgmgr.InstallOptions) ([]pkgmgr.Result, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	if opts.DryRun {
		return pkgmgr.PlannedAll(specs), nil
	}
	var results []pkgmgr.Result
	for _, spec := range specs {
		if m.isInstalled(ctx, spec.Name) {
			results = append(results, pkgmgr.Result{Spec: spec, Status: pkgmgr.AlreadyPresent})
			continue
		}
		args := []string{"install", "--id", spec.Name, "--exact", "--silent",
			"--accept-package-agreements", "--accept-source-agreements", "--source", "winget"}
		if spec.Version != "" {
			args = append(args, "--version", spec.Version)
		}
		args = append(args, spec.InstallArgs...)
		pkgmgr.Emit(opts, m.Name(), "installing %s", spec.Name)
		out, stderr, err := m.ex.Run(ctx, "", nil, "winget", args...)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if err != nil {
			res.Status = pkgmgr.Failed
			res.Err = pkgmgr.CommandError("winget install", args, out, stderr, err)
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
			res.Output = pkgmgr.TruncateOutput(out)
		}
		results = append(results, res)
	}
	return results, nil
}
