//go:build windows

package platform

import (
	"context"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

type windowsPlatform struct{ base }

func newPlatform(f fs.FS) Platform { return &windowsPlatform{base: newBase(f)} }

func (p *windowsPlatform) OS() OS     { return Windows }
func (p *windowsPlatform) Arch() Arch { return ArchOf(runtime.GOARCH) }

// roamingAppData returns %APPDATA%, falling back to the profile layout when
// the variable is missing (services, scheduled tasks, redirected profiles).
func (p *windowsPlatform) roamingAppData(ctx context.Context) (path.AbsPath, error) {
	if v := os.Getenv("APPDATA"); v != "" {
		if abs, err := p.expand(ctx, path.ExtPath(v)); err == nil {
			return abs, nil
		}
	}
	home, err := p.Home(ctx)
	if err != nil {
		return "", err
	}
	return home.Join("AppData/Roaming"), nil
}

func (p *windowsPlatform) localAppData(ctx context.Context) (path.AbsPath, error) {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		if abs, err := p.expand(ctx, path.ExtPath(v)); err == nil {
			return abs, nil
		}
	}
	home, err := p.Home(ctx)
	if err != nil {
		return "", err
	}
	return home.Join("AppData/Local"), nil
}

// documentsDir resolves the Documents known folder, honouring OneDrive
// redirection recorded in the registry.
func (p *windowsPlatform) documentsDir(ctx context.Context) (path.AbsPath, error) {
	if k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`, registry.QUERY_VALUE); err == nil {
		v, _, verr := k.GetStringValue("Personal")
		k.Close()
		if verr == nil && v != "" {
			if abs, err := p.expand(ctx, path.ExtPath(v)); err == nil {
				return abs, nil
			}
		}
	}
	home, err := p.Home(ctx)
	if err != nil {
		return "", err
	}
	return home.Join("Documents"), nil
}

func (p *windowsPlatform) ConfigDir(ctx context.Context) (path.AbsPath, error) {
	base, err := p.roamingAppData(ctx)
	if err != nil {
		return "", err
	}
	return base.Join("dotctl"), nil
}

func (p *windowsPlatform) StateDir(ctx context.Context) (path.AbsPath, error) {
	base, err := p.localAppData(ctx)
	if err != nil {
		return "", err
	}
	return base.Join("dotctl"), nil
}

func (p *windowsPlatform) CacheDir(ctx context.Context) (path.AbsPath, error) {
	base, err := p.localAppData(ctx)
	if err != nil {
		return "", err
	}
	return base.Join("dotctl/cache"), nil
}

func (p *windowsPlatform) RuntimeDir(ctx context.Context) (path.AbsPath, bool) {
	return "", false
}

func (p *windowsPlatform) ShellConfigs(ctx context.Context) ([]ShellConfig, error) {
	docs, err := p.documentsDir(ctx)
	if err != nil {
		return nil, err
	}
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	type spec struct {
		id, shell string
		path      path.AbsPath
	}
	specs := []spec{
		{"pwsh_profile_allhosts", "pwsh", docs.Join("PowerShell/profile.ps1")},
		{"pwsh_profile", "pwsh", docs.Join("PowerShell/Microsoft.PowerShell_profile.ps1")},
		{"powershell5_profile_allhosts", "powershell", docs.Join("WindowsPowerShell/profile.ps1")},
		{"powershell5_profile", "powershell", docs.Join("WindowsPowerShell/Microsoft.PowerShell_profile.ps1")},
		{"git_bash_profile", "bash", home.Join(".bash_profile")},
		{"git_bashrc", "bash", home.Join(".bashrc")},
		{"wslconfig", "wsl", home.Join(".wslconfig")},
		{"starship", "starship", home.Join(".config/starship.toml")},
	}
	out := make([]ShellConfig, 0, len(specs))
	for _, s := range specs {
		exists := p.exists(ctx, s.path)
		detected := ""
		if exists {
			detected = "Documents known folder"
			if s.shell == "wsl" || s.shell == "bash" {
				detected = "direct stat"
			}
		}
		out = append(out, ShellConfig{
			ID: s.id, Kind: "file", Path: s.path, Shell: s.shell,
			Scope: "user", Exists: exists, Detected: detected,
		})
	}
	return out, nil
}

func (p *windowsPlatform) EditorConfigs(ctx context.Context) ([]AppConfig, error) {
	roaming, err := p.roamingAppData(ctx)
	if err != nil {
		return nil, err
	}
	local, err := p.localAppData(ctx)
	if err != nil {
		return nil, err
	}
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	type spec struct {
		id   string
		path path.AbsPath
		kind string
	}
	specs := []spec{
		{"vscode", roaming.Join("Code/User"), "dir"},
		{"vscode-insiders", roaming.Join("Code - Insiders/User"), "dir"},
		{"cursor", roaming.Join("Cursor/User"), "dir"},
		{"vscodium", roaming.Join("VSCodium/User"), "dir"},
		{"nvim", local.Join("nvim"), "dir"},
		{"vim", home.Join(".vimrc"), "file"},
		{"vim", home.Join("vimfiles"), "dir"},
		{"jetbrains", roaming.Join("JetBrains"), "dir"},
		{"sublime", roaming.Join("Sublime Text/Packages/User"), "dir"},
		{"zed", roaming.Join("Zed"), "dir"},
	}
	out := make([]AppConfig, 0, len(specs))
	for _, s := range specs {
		if p.exists(ctx, s.path) {
			out = append(out, AppConfig{ID: s.id, Path: s.path, Kind: s.kind})
		}
	}
	return out, nil
}

func (p *windowsPlatform) SSHConfigs(ctx context.Context) ([]AppConfig, error) {
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	sshDir := home.Join(".ssh")
	if !p.exists(ctx, sshDir) {
		return nil, nil
	}
	out := []AppConfig{{ID: "ssh", Path: sshDir, Kind: "dir"}}
	for _, f := range []struct{ id, name string }{
		{"ssh-config", "config"},
		{"ssh-known-hosts", "known_hosts"},
		{"ssh-allowed-signers", "allowed_signers"},
	} {
		c := sshDir.Join(path.RelPath(f.name))
		if p.exists(ctx, c) {
			out = append(out, AppConfig{ID: f.id, Path: c, Kind: "file"})
		}
	}
	if p.exists(ctx, sshDir.Join("config.d")) {
		out = append(out, AppConfig{ID: "ssh-config-d", Path: sshDir.Join("config.d"), Kind: "dir"})
	}
	return out, nil
}

// TerminalConfigs finds Windows Terminal settings, including preview builds.
func (p *windowsPlatform) TerminalConfigs(ctx context.Context) ([]AppConfig, error) {
	local, err := p.localAppData(ctx)
	if err != nil {
		return nil, err
	}
	packages := local.Join("Packages")
	entries, err := p.f.ReadDir(ctx, packages)
	if err != nil {
		return nil, nil
	}
	prefixes := []string{
		"Microsoft.WindowsTerminal_",
		"Microsoft.WindowsTerminalPreview_",
		"Microsoft.WindowsTerminalCanary_",
	}
	var out []AppConfig
	for _, e := range entries {
		if e.Kind != fs.KindDir {
			continue
		}
		for _, prefix := range prefixes {
			if !strings.HasPrefix(e.Name, prefix) {
				continue
			}
			settings := e.Path.Join("LocalState/settings.json")
			if p.exists(ctx, settings) {
				out = append(out, AppConfig{ID: "windows-terminal", Path: settings, Kind: "file"})
			}
		}
	}
	return out, nil
}

// WSLConfigs reports WSL-related configuration. Files inside a distro are
// deliberately not returned: they are Linux files outside Windows semantics
// and dotctl never applies them.
func (p *windowsPlatform) WSLConfigs(ctx context.Context) ([]AppConfig, error) {
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	var out []AppConfig
	if c := home.Join(".wslconfig"); p.exists(ctx, c) {
		out = append(out, AppConfig{ID: "wslconfig", Path: c, Kind: "file"})
	}
	if d := home.Join(".wslconfig.d"); p.exists(ctx, d) {
		out = append(out, AppConfig{ID: "wslconfig-d", Path: d, Kind: "dir"})
	}
	return out, nil
}

func (p *windowsPlatform) PackageManagerHints() []string {
	return []string{"winget", "scoop", "cargo", "npm", "choco"}
}

func (p *windowsPlatform) DetectDistro(ctx context.Context) (Distro, error) {
	return Distro{ID: "windows", Family: "windows"}, nil
}
