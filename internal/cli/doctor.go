package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	gover "go/version"

	"github.com/gofrs/flock"
	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/tui"
)

// minGoVersion is the oldest Go runtime dotctl builds against (see go.mod).
// The check is advisory: a binary always contains its own runtime, so this
// catches a build from an unexpectedly old toolchain, not a user action.
const minGoVersion = "go1.26"

// doctorRow is one line of a doctor section.
type doctorRow struct {
	check   string
	status  string
	details string
	kind    tui.Kind
}

// doctorSection groups related checks under one heading.
type doctorSection struct {
	title string
	rows  []doctorRow
}

func newDoctorCmd(cfg *Config) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose the environment and configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p := cfg.platform()

			payload := map[string]any{
				"os":   string(p.OS()),
				"arch": string(p.Arch()),
			}
			sections := []doctorSection{environmentSection(ctx, cfg, p, payload)}
			sections = append(sections, runtimeSection(ctx, cfg, payload))
			sections = append(sections, gitSection(ctx, cfg, payload))
			sections = append(sections, capabilitiesSection(ctx, cfg, p, payload))
			sections = append(sections, managersSection(ctx, cfg, payload))
			sections = append(sections, manifestSection(ctx, cfg, payload))
			sections = append(sections, stateSection(ctx, cfg, payload))

			if cfg.JSON {
				return cfg.printJSON(payload)
			}

			cfg.title("dotctl doctor")
			for i, section := range sections {
				if i > 0 {
					cfg.printf("\n")
				}
				cfg.printf("%s\n", cfg.ui().Section(section.title))
				if table := cfg.doctorTable(section.rows); table != "" {
					cfg.printf("%s\n", table)
				}
			}
			return nil
		},
	}
}

// doctorTable renders one Check / Status / Details table.
func (c *Config) doctorTable(rows []doctorRow) string {
	if len(rows) == 0 {
		return ""
	}
	cells := make([][]string, 0, len(rows))
	kinds := make([]tui.Kind, 0, len(rows))
	for _, r := range rows {
		cells = append(cells, []string{r.check, r.status, r.details})
		kinds = append(kinds, r.kind)
	}
	return c.ui().RenderTable(tui.TableSpec{
		Headers: []string{"CHECK", "STATUS", "DETAILS"},
		Rows:    cells,
		Kinds:   map[int][]tui.Kind{1: kinds},
	})
}

func okRow(check, details string) doctorRow {
	return doctorRow{check: check, status: badgeOK, details: details, kind: tui.KindSuccess}
}

func warnRow(check, details string) doctorRow {
	return doctorRow{check: check, status: badgeWarn, details: details, kind: tui.KindWarning}
}

func missingRow(check, details string) doctorRow {
	return doctorRow{check: check, status: badgeMissing, details: details, kind: tui.KindError}
}

func infoRow(check, details string) doctorRow {
	return doctorRow{check: check, status: badgeInfo, details: details, kind: tui.KindInfo}
}

func environmentSection(ctx context.Context, cfg *Config, p platform.Platform, payload map[string]any) doctorSection {
	rows := []doctorRow{
		okRow("OS", fmt.Sprintf("%s/%s", p.OS(), p.Arch())),
	}
	shell := primaryShell(p, ctx)
	if shell == "" {
		shell = "not detected"
		rows = append(rows, warnRow("Shell", shell))
	} else {
		rows = append(rows, okRow("Shell", shell))
	}
	if home, err := p.Home(ctx); err == nil {
		rows = append(rows, okRow("Home", home.String()))
		payload["home"] = home.String()
	} else {
		rows = append(rows, missingRow("Home", err.Error()))
	}
	if cfgDir, err := p.ConfigDir(ctx); err == nil {
		rows = append(rows, okRow("Config dir", cfgDir.String()))
		payload["config_dir"] = cfgDir.String()
	} else {
		rows = append(rows, missingRow("Config dir", err.Error()))
	}
	if stateDir, err := p.StateDir(ctx); err == nil {
		rows = append(rows, okRow("State dir", stateDir.String()))
		payload["state_dir"] = stateDir.String()
	} else {
		rows = append(rows, missingRow("State dir", err.Error()))
	}
	if distro, err := p.DetectDistro(ctx); err == nil && p.OS() == "linux" {
		rows = append(rows, okRow("Distro", fmt.Sprintf("%s (family %s, wsl=%v)", distro.ID, distro.Family, distro.WSL)))
		payload["distro"] = map[string]any{"id": distro.ID, "family": distro.Family, "wsl": distro.WSL}
	}
	return doctorSection{title: "Environment", rows: rows}
}

// runtimeSection reports the Go runtime the binary was built with. dotctl
// compiles its dependencies in, so a mismatch is a build problem, not a
// missing dependency the user can install.
func runtimeSection(ctx context.Context, cfg *Config, payload map[string]any) doctorSection {
	version := runtime.Version()
	row := okRow("Go runtime", version)
	kind := "ok"
	if !gover.IsValid(version) || gover.Compare(version, minGoVersion) < 0 {
		row = warnRow("Go runtime", fmt.Sprintf("%s (want %s or newer; rebuild with a current toolchain)", version, minGoVersion))
		kind = "unsupported"
	}
	payload["runtime"] = map[string]any{
		"go": version, "minimum": minGoVersion, "state": kind,
		"goos": runtime.GOOS, "goarch": runtime.GOARCH,
	}
	return doctorSection{title: "Runtime", rows: []doctorRow{row}}
}

// gitSection checks that git exists and can be attributed. dotctl never runs
// git itself, but the repository workflow does, so a broken identity is worth
// naming before the first commit.
func gitSection(ctx context.Context, cfg *Config, payload map[string]any) doctorSection {
	rows := make([]doctorRow, 0, 3)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		rows = append(rows, warnRow("git", "not found in PATH (hint: install git, then reopen the terminal)"))
		payload["git"] = map[string]any{"available": false, "reason": "not found in PATH"}
		return doctorSection{title: "Git", rows: rows}
	}
	ver := "unknown"
	if out, err := runGit(ctx, "version"); err == nil {
		ver = strings.TrimSpace(out)
	}
	rows = append(rows, okRow("git", fmt.Sprintf("%s (%s)", ver, gitPath)))

	name, nameErr := runGit(ctx, "config", "--get", "user.name")
	email, emailErr := runGit(ctx, "config", "--get", "user.email")
	gitInfo := map[string]any{"available": true, "path": gitPath, "version": ver}
	switch {
	case nameErr != nil || strings.TrimSpace(name) == "":
		rows = append(rows, warnRow("user.name", `not set (hint: git config --global user.name "Your Name")`))
		gitInfo["user_name"] = ""
	default:
		rows = append(rows, okRow("user.name", strings.TrimSpace(name)))
		gitInfo["user_name"] = strings.TrimSpace(name)
	}
	switch {
	case emailErr != nil || strings.TrimSpace(email) == "":
		rows = append(rows, warnRow("user.email", "not set (hint: git config --global user.email you@example.com)"))
		gitInfo["user_email"] = ""
	default:
		rows = append(rows, okRow("user.email", strings.TrimSpace(email)))
		gitInfo["user_email"] = strings.TrimSpace(email)
	}
	payload["git"] = gitInfo
	return doctorSection{title: "Git", rows: rows}
}

// runGit runs a short, non-interactive git query with a timeout.
func runGit(ctx context.Context, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func capabilitiesSection(ctx context.Context, cfg *Config, p platform.Platform, payload map[string]any) doctorSection {
	var rows []doctorRow
	caps, err := p.Caps(ctx)
	if err != nil {
		rows = append(rows, missingRow("Capabilities", err.Error()))
		return doctorSection{title: "Capabilities", rows: rows}
	}
	yesNo := func(v bool) string {
		if v {
			return "yes"
		}
		return "no"
	}
	symlinkKind := tui.KindSuccess
	symlinkDetail := yesNo(caps.Symlink)
	if !caps.Symlink && p.OS() == "windows" {
		symlinkDetail = `no (enable Developer Mode, or use link = "copy")`
		symlinkKind = tui.KindWarning
	}
	rows = append(rows, doctorRow{check: "Symlinks", status: badgeOK, details: symlinkDetail, kind: symlinkKind})
	if !caps.Symlink && symlinkKind == tui.KindWarning {
		rows[len(rows)-1].status = badgeWarn
	}
	adminKind := tui.KindSuccess
	adminStatus := badgeOK
	if !caps.Admin {
		adminKind = tui.KindMuted
		adminStatus = badgeDisabled
	}
	rows = append(rows,
		okRow("Junctions", yesNo(caps.Junction)),
		okRow("Hard links", yesNo(caps.Hardlink)),
		doctorRow{check: "Admin/root", status: adminStatus, details: yesNo(caps.Admin), kind: adminKind},
	)
	devKind := tui.KindSuccess
	devStatus := badgeOK
	if !caps.DeveloperMode {
		devKind = tui.KindMuted
		devStatus = badgeDisabled
	}
	rows = append(rows, doctorRow{check: "Developer mode", status: devStatus, details: yesNo(caps.DeveloperMode), kind: devKind})
	longKind := tui.KindSuccess
	longStatus := badgeOK
	if caps.MaxPathLen == 260 {
		longKind = tui.KindWarning
		longStatus = badgeWarn
	}
	rows = append(rows, doctorRow{
		check: "Long paths", status: longStatus,
		details: fmt.Sprintf("%s (max %d)", yesNo(caps.LongPaths), caps.MaxPathLen), kind: longKind,
	})
	payload["capabilities"] = map[string]any{
		"symlink": caps.Symlink, "junction": caps.Junction, "hardlink": caps.Hardlink,
		"admin": caps.Admin, "developer_mode": caps.DeveloperMode,
		"long_paths": caps.LongPaths, "max_path_len": caps.MaxPathLen,
	}
	if caps.MaxPathLen == 260 {
		payload["warnings"] = []string{"long path support is off; paths over 260 characters will fail"}
	}
	return doctorSection{title: "Capabilities", rows: rows}
}

func managersSection(ctx context.Context, cfg *Config, payload map[string]any) doctorSection {
	rows := make([]doctorRow, 0, len(pkgmgr.KnownManagers()))
	managers := make([]map[string]any, 0, len(pkgmgr.KnownManagers()))
	reg := cfg.registry(ctx)
	names := append([]string(nil), pkgmgr.KnownManagers()...)
	sort.Strings(names)
	for _, name := range names {
		m, ok := reg.Get(name)
		if !ok {
			continue
		}
		rep := m.Probe(ctx)
		badge, kind := availabilityBadge(rep.State.String())
		details := rep.Version
		if details == "" {
			details = rep.Reason
		}
		if rep.State != pkgmgr.Available && rep.Remediation != "" {
			if details != "" {
				details += " · "
			}
			details += rep.Remediation
		}
		rows = append(rows, doctorRow{check: name, status: badge, details: details, kind: kind})
		managers = append(managers, map[string]any{
			"manager": name, "state": rep.State.String(), "version": rep.Version,
			"reason": rep.Reason, "remediation": rep.Remediation,
		})
	}
	payload["package_managers"] = managers
	return doctorSection{title: "Package managers", rows: rows}
}

func manifestSection(ctx context.Context, cfg *Config, payload map[string]any) doctorSection {
	var rows []doctorRow
	m, err := cfg.loadManifest(ctx)
	if err != nil {
		rows = append(rows, missingRow("Manifest", err.Error()))
		payload["manifest"] = map[string]any{"valid": false, "error": err.Error()}
		return doctorSection{title: "Manifest", rows: rows}
	}
	rows = append(rows, okRow("Manifest", fmt.Sprintf("%d dotfiles, %d profiles", len(m.Dotfiles), len(m.Profiles))))
	payload["manifest"] = map[string]any{
		"valid": true, "dotfiles": len(m.Dotfiles), "profiles": len(m.Profiles),
	}
	if row, ok := identityRow(ctx, cfg, m); ok {
		rows = append(rows, row)
	}
	if m.Secrets != nil {
		ageDetail := "built-in age engine (no external binary needed)"
		ageRow := okRow("age", ageDetail)
		if m.Secrets.Passphrase && os.Getenv(crypto.EnvPassword) == "" {
			ageRow = warnRow("age", "built-in engine, but passphrase mode has no "+crypto.EnvPassword+
				" set (hint: export it before apply)")
		}
		rows = append(rows, ageRow)
		payload["age"] = map[string]any{
			"engine": "built-in", "passphrase": m.Secrets.Passphrase,
			"password_set": os.Getenv(crypto.EnvPassword) != "",
		}
	}
	return doctorSection{title: "Manifest", rows: rows}
}

func stateSection(ctx context.Context, cfg *Config, payload map[string]any) doctorSection {
	var rows []doctorRow
	dir, err := cfg.stateDir(ctx)
	if err != nil {
		rows = append(rows, missingRow("State", err.Error()))
		return doctorSection{title: "State", rows: rows}
	}
	statePath := dir.Join("state.json")
	if ok, _ := fs.Exists(ctx, cfg.realFSOr(), statePath); ok {
		info, statErr := cfg.realFSOr().Lstat(ctx, statePath)
		if statErr != nil {
			rows = append(rows, warnRow("state.json", fmt.Sprintf("%s (%v)", statePath, statErr)))
			payload["state"] = map[string]any{"path": statePath.String(), "exists": true, "error": statErr.Error()}
		} else {
			rows = append(rows, okRow("state.json", fmt.Sprintf("%s (mode %04o)", statePath, uint32(info.Mode.Perm()))))
			payload["state"] = map[string]any{"path": statePath.String(), "exists": true, "mode": fmt.Sprintf("%04o", uint32(info.Mode.Perm()))}
		}
	} else {
		rows = append(rows, infoRow("state.json", fmt.Sprintf("not created yet (%s)", statePath)))
		payload["state"] = map[string]any{"path": statePath.String(), "exists": false}
	}
	rows = append(rows, writabilityRow(ctx, cfg, dir))
	if lockRow, locked := stateLockRow(ctx, dir); lockRow.check != "" {
		rows = append(rows, lockRow)
		payload["state_lock"] = map[string]any{"locked": locked, "path": dir.Join("state.lock").String()}
	}
	return doctorSection{title: "State", rows: rows}
}

// writabilityRow proves the state directory is writable. Diagnostics must not
// create the directory: when it is missing it reports that apply will create
// it, and only an existing directory gets a probe file (created and removed
// within the same call).
func writabilityRow(ctx context.Context, cfg *Config, dir path.AbsPath) doctorRow {
	f := cfg.realFSOr()
	if info, err := f.Lstat(ctx, dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return infoRow("writable", fmt.Sprintf("not created yet (%s); apply will create it", dir))
		}
		return warnRow("writable", fmt.Sprintf("cannot inspect %s: %v (hint: check permissions or pass --state-dir)", dir, err))
	} else if info.Kind != fs.KindDir {
		return warnRow("writable", fmt.Sprintf("%s exists but is not a directory (hint: pass --state-dir)", dir))
	}
	probe := dir.Join(path.RelPath(fmt.Sprintf(".doctor-%d.tmp", os.Getpid())))
	if err := f.WriteFile(ctx, probe, []byte("dotctl doctor"), fs.WriteOptions{Mode: 0o600, Overwrite: true}); err != nil {
		return warnRow("writable", fmt.Sprintf("cannot write in %s: %v (hint: check permissions or pass --state-dir)", dir, err))
	}
	if err := f.Remove(ctx, probe); err != nil {
		return warnRow("writable", fmt.Sprintf("probe file %s could not be removed: %v", probe, err))
	}
	return okRow("writable", dir.String())
}

// stateLockRow reports whether another dotctl process holds the state lock.
func stateLockRow(ctx context.Context, dir path.AbsPath) (doctorRow, bool) {
	lockPath := dir.Join("state.lock")
	if _, err := os.Stat(dir.Native()); errors.Is(err, os.ErrNotExist) {
		return infoRow("lock", "not created yet; apply will create the state directory"), false
	}
	fl := flock.New(lockPath.Native())
	locked, err := fl.TryLock()
	if err != nil {
		return warnRow("lock", fmt.Sprintf("cannot open %s: %v (hint: check the state directory permissions)", lockPath, err)), false
	}
	if !locked {
		return warnRow("lock", "held: another dotctl process is running (hint: wait for it, then retry)"), true
	}
	if err := fl.Unlock(); err != nil {
		return warnRow("lock", fmt.Sprintf("released the probe lock with an error: %v", err)), false
	}
	return okRow("lock", "free"), false
}

func identityRow(ctx context.Context, cfg *Config, m *manifest.Manifest) (doctorRow, bool) {
	if m.Secrets == nil {
		return doctorRow{}, false
	}
	if m.Secrets.Passphrase {
		return infoRow("Secrets", "passphrase mode (set "+crypto.EnvPassword+")"), true
	}
	if m.Secrets.IdentityFile == "" {
		return doctorRow{}, false
	}
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return doctorRow{}, false
	}
	abs, err := path.Expand(path.ExtPath(m.Secrets.IdentityFile), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	if err != nil {
		return warnRow("Identity", err.Error()), true
	}
	info, err := cfg.realFSOr().Lstat(ctx, abs)
	if err != nil {
		return missingRow("Identity", abs.String()+" (missing)"), true
	}
	if info.Mode&0o077 != 0 {
		return warnRow("Identity", fmt.Sprintf("%s has mode %04o; use 0600", abs, info.Mode)), true
	}
	return okRow("Identity", abs.String()+" (0600 ok)"), true
}
