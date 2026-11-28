//go:build linux

package platform

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

type linuxPlatform struct{ base }

func newPlatform(f fs.FS) Platform { return &linuxPlatform{base: newBase(f)} }

func (p *linuxPlatform) OS() OS     { return Linux }
func (p *linuxPlatform) Arch() Arch { return ArchOf(runtime.GOARCH) }

func (p *linuxPlatform) ConfigDir(ctx context.Context) (path.AbsPath, error) {
	return p.xdgDir(ctx, "XDG_CONFIG_HOME", func(home path.AbsPath) path.AbsPath {
		return home.Join(".config/dotctl")
	})
}

func (p *linuxPlatform) StateDir(ctx context.Context) (path.AbsPath, error) {
	return p.xdgDir(ctx, "XDG_STATE_HOME", func(home path.AbsPath) path.AbsPath {
		return home.Join(".local/state/dotctl")
	})
}

func (p *linuxPlatform) CacheDir(ctx context.Context) (path.AbsPath, error) {
	return p.xdgDir(ctx, "XDG_CACHE_HOME", func(home path.AbsPath) path.AbsPath {
		return home.Join(".cache/dotctl")
	})
}

func (p *linuxPlatform) xdgDir(ctx context.Context, envName string, fallback func(path.AbsPath) path.AbsPath) (path.AbsPath, error) {
	home, err := p.Home(ctx)
	if err != nil {
		return "", err
	}
	if v := os.Getenv(envName); v != "" {
		abs, err := path.Expand(path.ExtPath(v), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return "", fmt.Errorf("%s: %w", envName, err)
		}
		return abs.Join("dotctl"), nil
	}
	return fallback(home), nil
}

func (p *linuxPlatform) RuntimeDir(ctx context.Context) (path.AbsPath, bool) {
	if v := os.Getenv("XDG_RUNTIME_DIR"); v != "" {
		if abs, err := p.expand(ctx, path.ExtPath(v)); err == nil {
			return abs, true
		}
	}
	return "", false
}

func (p *linuxPlatform) ShellConfigs(ctx context.Context) ([]ShellConfig, error) {
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	primary := ""
	if sh := os.Getenv("SHELL"); sh != "" {
		primary = strings.TrimPrefix(strings.ToLower(sh[strings.LastIndexByte(sh, '/')+1:]), "-")
	}
	candidates := []ShellConfig{
		{ID: "bashrc", Kind: "file", Path: home.Join(".bashrc"), Shell: "bash"},
		{ID: "bash_profile", Kind: "file", Path: home.Join(".bash_profile"), Shell: "bash"},
		{ID: "profile", Kind: "file", Path: home.Join(".profile"), Shell: "sh"},
		{ID: "bash_aliases", Kind: "file", Path: home.Join(".bash_aliases"), Shell: "bash"},
		{ID: "zshrc", Kind: "file", Path: home.Join(".zshrc"), Shell: "zsh"},
		{ID: "zprofile", Kind: "file", Path: home.Join(".zprofile"), Shell: "zsh"},
		{ID: "zshenv", Kind: "file", Path: home.Join(".zshenv"), Shell: "zsh"},
		{ID: "fish_config", Kind: "file", Path: home.Join(".config/fish/config.fish"), Shell: "fish"},
		{ID: "inputrc", Kind: "file", Path: home.Join(".inputrc"), Shell: "readline"},
		{ID: "tmux", Kind: "file", Path: home.Join(".tmux.conf"), Shell: "tmux"},
		{ID: "starship", Kind: "file", Path: home.Join(".config/starship.toml"), Shell: "starship"},
	}
	out := make([]ShellConfig, 0, len(candidates))
	for _, c := range candidates {
		c.Scope = "user"
		c.Exists = p.exists(ctx, c.Path)
		if c.Shell == primary {
			c.Detected = "primary shell ($SHELL)"
		} else if c.Exists {
			c.Detected = "default path"
		}
		out = append(out, c)
	}
	return out, nil
}

func (p *linuxPlatform) EditorConfigs(ctx context.Context) ([]AppConfig, error) {
	home, err := p.Home(ctx)
	if err != nil {
		return nil, err
	}
	configRoot := home.Join(".config")
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		if abs, err := p.expand(ctx, path.ExtPath(v)); err == nil {
			configRoot = abs
		}
	}
	type spec struct {
		id   string
		path path.AbsPath
		kind string
	}
	specs := []spec{
		{"vscode", configRoot.Join("Code/User"), "dir"},
		{"vscode-insiders", configRoot.Join("Code - Insiders/User"), "dir"},
		{"cursor", configRoot.Join("Cursor/User"), "dir"},
		{"vscodium", configRoot.Join("VSCodium/User"), "dir"},
		{"nvim", configRoot.Join("nvim"), "dir"},
		{"vim", home.Join(".vimrc"), "file"},
		{"vim", home.Join(".vim"), "dir"},
		{"jetbrains", configRoot.Join("JetBrains"), "dir"},
		{"sublime", configRoot.Join("sublime-text/Packages/User"), "dir"},
		{"zed", configRoot.Join("zed"), "dir"},
		{"emacs", home.Join(".emacs.d"), "dir"},
	}
	out := make([]AppConfig, 0, len(specs))
	for _, s := range specs {
		if p.exists(ctx, s.path) {
			out = append(out, AppConfig{ID: s.id, Path: s.path, Kind: s.kind})
		}
	}
	return out, nil
}

func (p *linuxPlatform) SSHConfigs(ctx context.Context) ([]AppConfig, error) {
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

func (p *linuxPlatform) TerminalConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, nil
}

func (p *linuxPlatform) WSLConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, nil
}

func (p *linuxPlatform) PackageManagerHints() []string {
	return []string{"apt", "cargo", "npm", "pnpm", "go"}
}

func (p *linuxPlatform) DetectDistro(ctx context.Context) (Distro, error) {
	d := Distro{ID: "unknown", Family: "unknown"}
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		b, err = os.ReadFile("/usr/lib/os-release")
		if err != nil {
			return d, nil
		}
	}
	fields := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		fields[k] = strings.Trim(v, `"'`)
	}
	if id := fields["ID"]; id != "" {
		d.ID = id
	}
	like := fields["ID_LIKE"] + " " + d.ID
	switch {
	case strings.Contains(like, "debian"), strings.Contains(like, "ubuntu"):
		d.Family = "debian"
	case strings.Contains(like, "rhel"), strings.Contains(like, "fedora"), strings.Contains(like, "centos"):
		d.Family = "rhel"
	case strings.Contains(like, "arch"):
		d.Family = "arch"
	case strings.Contains(like, "suse"):
		d.Family = "suse"
	}
	if rel, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		d.WSL = strings.Contains(strings.ToLower(string(rel)), "microsoft")
	}
	return d, nil
}
