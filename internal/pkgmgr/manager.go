// Package pkgmgr defines dotctl's package manager adapter interface and the
// per-OS adapters (apt, cargo, npm, pnpm, winget, scoop, choco).
//
// The interface models "not installed", "not available on this OS", "needs
// privileges", and "broken CLI" as data so `apply` can degrade gracefully
// instead of failing.
package pkgmgr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dotctl/dotctl/internal/platform"
)

// Availability is the state of a package manager on this machine.
type Availability int

// Availability states.
const (
	// Available means the CLI exists and responds.
	Available Availability = iota
	// CLIMissing means the manager is not installed.
	CLIMissing
	// UnsupportedOS means this manager has no adapter for this OS.
	UnsupportedOS
	// NeedsPrivilege means it needs sudo/admin that is not available.
	NeedsPrivilege
	// NeedsSetup means it needs a bucket, source agreement, or similar.
	NeedsSetup
	// Broken means the CLI exists but does not work.
	Broken
)

// String implements fmt.Stringer.
func (a Availability) String() string {
	switch a {
	case Available:
		return "available"
	case CLIMissing:
		return "cli-missing"
	case UnsupportedOS:
		return "unsupported-os"
	case NeedsPrivilege:
		return "needs-privilege"
	case NeedsSetup:
		return "needs-setup"
	case Broken:
		return "broken"
	default:
		return "unknown"
	}
}

// AvailabilityReport explains a manager's state.
type AvailabilityReport struct {
	Manager     string
	OS          platform.OS
	State       Availability
	CLIPath     string
	Version     string
	Reason      string
	Remediation string
	Elevated    bool
}

// Usable reports whether the manager can be queried and installed from.
func (r AvailabilityReport) Usable() bool { return r.State == Available }

// Spec is one package to install.
type Spec struct {
	Name        string
	Version     string
	Optional    bool
	Profiles    []string
	InstallArgs []string
}

// InstalledPackage is one row from a manager's installed query.
type InstalledPackage struct {
	Name    string
	Version string
	Source  string
}

// ResultStatus is the outcome for one spec.
type ResultStatus int

// Result statuses.
const (
	// Installed means the adapter performed the install.
	Installed ResultStatus = iota
	// AlreadyPresent means the package was already installed and no command ran.
	AlreadyPresent
	// Planned means a dry run would have installed it.
	Planned
	// Failed means the install failed.
	Failed
	// Skipped means the manager could not install it (optional or unavailable).
	Skipped
)

// String implements fmt.Stringer.
func (s ResultStatus) String() string {
	switch s {
	case Installed:
		return "installed"
	case AlreadyPresent:
		return "already-present"
	case Planned:
		return "planned"
	case Failed:
		return "failed"
	case Skipped:
		return "skipped"
	default:
		return "unknown"
	}
}

// Result is the outcome of one spec.
type Result struct {
	Spec    Spec
	Status  ResultStatus
	Version string
	Err     error
	Output  string
}

// Event is progress output from an adapter.
type Event struct {
	Manager string
	Message string
}

// InstallOptions controls installation.
type InstallOptions struct {
	// DryRun means construct no commands and report Planned instead.
	DryRun bool
	// Elevated means the caller already has root/admin rights.
	Elevated bool
	// Timeout bounds each manager invocation.
	Timeout time.Duration
	// OnEvent receives progress; may be nil.
	OnEvent func(Event)
}

// Manager is the adapter interface.
type Manager interface {
	// Name is the manifest key: "apt", "winget", …
	Name() string
	// SupportedOS lists the OSes this adapter can run on.
	SupportedOS() []platform.OS
	// Probe reports availability without prompting or elevating.
	Probe(ctx context.Context) AvailabilityReport
	// Installed returns the installed package set.
	Installed(ctx context.Context) ([]InstalledPackage, error)
	// Install installs the given specs idempotently.
	Install(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}

// Upgrader is optional.
type Upgrader interface {
	Upgrade(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}

// Remover is optional.
type Remover interface {
	Remove(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}

// ErrUnsupported is returned by optional capabilities an adapter lacks.
var ErrUnsupported = errors.New("pkgmgr: operation not supported by this adapter")

// Registry maps manager names to adapters for the current OS.
type Registry interface {
	For(os platform.OS) []Manager
	Get(name string) (Manager, bool)
}

// --- shared helpers -------------------------------------------------------

// knownManagers lists every manager name the manifest schema accepts.
var knownManagers = []string{"apt", "cargo", "npm", "pnpm", "winget", "scoop", "choco", "go"}

// KnownManager reports whether name is a manager the schema understands.
func KnownManager(name string) bool {
	n := lower(strings.TrimSpace(name))
	for _, k := range knownManagers {
		if k == n {
			return true
		}
	}
	return false
}

// KnownManagers returns the accepted manager names in stable order.
func KnownManagers() []string { return append([]string(nil), knownManagers...) }

// filterPresent marks specs already installed and returns the remaining ones.
func filterPresent(specs []Spec, installed []InstalledPackage) (results []Result, todo []Spec) {
	have := make(map[string]string, len(installed))
	for _, p := range installed {
		have[lower(p.Name)] = p.Version
	}
	for _, s := range specs {
		if v, ok := have[lower(s.Name)]; ok {
			results = append(results, Result{Spec: s, Status: AlreadyPresent, Version: v})
			continue
		}
		todo = append(todo, s)
	}
	return results, todo
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func emit(opts InstallOptions, manager, format string, args ...any) {
	if opts.OnEvent != nil {
		opts.OnEvent(Event{Manager: manager, Message: fmt.Sprintf(format, args...)})
	}
}

// SkipAll marks every spec as skipped with a reason.
func SkipAll(specs []Spec, reason string) []Result {
	out := make([]Result, 0, len(specs))
	for _, s := range specs {
		out = append(out, Result{Spec: s, Status: Skipped, Err: errors.New(reason)})
	}
	return out
}

// --- exported helpers used by adapters ------------------------------------

// CommandError formats a failed invocation with truncated, scrubbed output.
func CommandError(name string, args []string, stdout, stderr []byte, err error) error {
	return commandError(name, args, stdout, stderr, err)
}

// FilterPresent splits specs into already-present results and remaining work.
func FilterPresent(specs []Spec, installed []InstalledPackage) ([]Result, []Spec) {
	return filterPresent(specs, installed)
}

// PlannedAll reports every spec as planned (dry run).
func PlannedAll(specs []Spec) []Result {
	out := make([]Result, 0, len(specs))
	for _, s := range specs {
		out = append(out, Result{Spec: s, Status: Planned})
	}
	return out
}

// FailedAll reports every spec as failed with the same cause.
func FailedAll(specs []Spec, err error) []Result {
	out := make([]Result, 0, len(specs))
	for _, s := range specs {
		out = append(out, Result{Spec: s, Status: Failed, Err: err})
	}
	return out
}

// Emit sends a progress event when a callback is configured.
func Emit(opts InstallOptions, manager, format string, args ...any) {
	emit(opts, manager, format, args...)
}

// TruncateOutput trims command output for display.
func TruncateOutput(b []byte) string {
	return truncate(strings.TrimSpace(string(b)), 4000)
}

// PrivilegeError builds an actionable privilege error.
func PrivilegeError(manager string, stdout, stderr []byte, err error) error {
	out := TruncateOutput(stderr)
	if out == "" {
		out = TruncateOutput(stdout)
	}
	return fmt.Errorf("%s: needs root or passwordless sudo (sudo -n): %w: %s", manager, err, out)
}
