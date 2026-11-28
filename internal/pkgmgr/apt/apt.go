// Package apt adapts APT on Debian/Ubuntu systems.
package apt

import (
	"context"
	"strings"
	"time"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Manager is the APT adapter.
type Manager struct {
	ex pkgmgr.Execer
}

// New returns an APT adapter.
func New(ex pkgmgr.Execer) *Manager { return &Manager{ex: ex} }

// Name implements pkgmgr.Manager.
func (m *Manager) Name() string { return "apt" }

// SupportedOS implements pkgmgr.Manager.
func (m *Manager) SupportedOS() []platform.OS { return []platform.OS{platform.Linux} }

// Probe implements pkgmgr.Manager.
func (m *Manager) Probe(ctx context.Context) pkgmgr.AvailabilityReport {
	r := pkgmgr.AvailabilityReport{Manager: m.Name(), OS: platform.Linux}
	path, err := m.ex.LookPath("apt-get")
	if err != nil {
		r.State = pkgmgr.CLIMissing
		r.Reason = "apt-get not found in PATH"
		r.Remediation = "the apt adapter requires a Debian or Ubuntu system"
		return r
	}
	r.CLIPath = path
	if v, err := aptVersion(ctx, m.ex); err == nil {
		r.Version = v
	}
	r.Elevated = isRoot(ctx, m.ex)
	r.State = pkgmgr.Available
	if !r.Elevated {
		r.Reason = "not root; installs use `sudo -n`, which fails without passwordless sudo"
	}
	return r
}

// Installed implements pkgmgr.Manager using dpkg-query.
func (m *Manager) Installed(ctx context.Context) ([]pkgmgr.InstalledPackage, error) {
	out, stderr, err := m.ex.Run(ctx, "", nil, "dpkg-query",
		"-W", "-f=${Package} ${Version}\n")
	if err != nil {
		return nil, pkgmgr.CommandError("dpkg-query", []string{"-W"}, out, stderr, err)
	}
	var pkgs []pkgmgr.InstalledPackage
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 1 {
			continue
		}
		name := fields[0]
		version := ""
		if len(fields) > 1 {
			version = fields[1]
		}
		pkgs = append(pkgs, pkgmgr.InstalledPackage{Name: name, Version: version, Source: "apt"})
	}
	return pkgs, nil
}

// Install implements pkgmgr.Manager.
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
	if len(todo) == 0 {
		return results, nil
	}
	elevated := opts.Elevated || isRoot(ctx, m.ex)
	prefix := []string{}
	if !elevated {
		prefix = []string{"sudo", "-n"}
	}
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	for _, spec := range todo {
		pkgName := spec.Name
		if spec.Version != "" && !strings.ContainsAny(spec.Version, "*?!<>") {
			pkgName = spec.Name + "=" + spec.Version
		}
		args := append(append([]string{}, prefix...), "apt-get", "install", "-y", "--no-install-recommends", pkgName)
		pkgmgr.Emit(opts, m.Name(), "installing %s", spec.Name)
		out, stderr, err := m.ex.Run(ctx, "", env, args[0], args[1:]...)
		res := pkgmgr.Result{Spec: spec, Version: spec.Version}
		if err != nil {
			res.Status = pkgmgr.Failed
			if !elevated {
				res.Err = pkgmgr.PrivilegeError(m.Name(), out, stderr, err)
			} else {
				res.Err = pkgmgr.CommandError("apt-get install", args[1:], out, stderr, err)
			}
			res.Output = pkgmgr.TruncateOutput(stderr)
		} else {
			res.Status = pkgmgr.Installed
			res.Output = pkgmgr.TruncateOutput(out)
		}
		results = append(results, res)
	}
	return results, nil
}

func aptVersion(ctx context.Context, ex pkgmgr.Execer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, stderr, err := ex.Run(ctx, "", nil, "apt-get", "--version")
	if err != nil {
		return "", pkgmgr.CommandError("apt-get --version", nil, out, stderr, err)
	}
	line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	return line, nil
}

func isRoot(ctx context.Context, ex pkgmgr.Execer) bool {
	if _, _, err := ex.Run(ctx, "", nil, "id", "-u"); err != nil {
		return false
	}
	out, _, err := ex.Run(ctx, "", nil, "id", "-u")
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "0"
}
