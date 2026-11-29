package cli

import (
	"context"
	"strings"

	"github.com/dotctl/dotctl/internal/path"
)

// adoptClass is where a newly adopted file belongs in the repository.
type adoptClass struct {
	source path.RelPath
	tags   []string
	// secret marks content that should not be committed in plaintext: the
	// entry gets mode 0600 and a warning when --encrypt was not used.
	secret bool
}

// classifyAddSource maps a target to a repository-relative source, using the
// same folder and id conventions as `dotctl scan`. Platform discovery runs
// first (it knows Documents/XDG layouts); a static fallback covers files the
// detectors do not enumerate.
func classifyAddSource(ctx context.Context, cfg *Config, target, home path.AbsPath) adoptClass {
	if class, ok := discoverAddSource(ctx, cfg, target); ok {
		return class
	}
	return fallbackAddSource(target, home)
}

func discoverAddSource(ctx context.Context, cfg *Config, target path.AbsPath) (adoptClass, bool) {
	p := cfg.platform()
	key := target.Key()

	if configs, err := p.ShellConfigs(ctx); err == nil {
		for _, c := range configs {
			if c.Path.Key() == key {
				return adoptClass{source: path.RelPath("shell/" + c.ID), tags: []string{"shell"}}, true
			}
		}
	}
	if apps, err := p.EditorConfigs(ctx); err == nil {
		for _, a := range apps {
			if a.Path.Key() == key && a.Kind == "file" {
				return adoptClass{source: path.RelPath("editor/" + a.ID), tags: []string{"editor"}}, true
			}
		}
	}
	if apps, err := p.SSHConfigs(ctx); err == nil {
		for _, a := range apps {
			if a.Path.Key() != key {
				continue
			}
			switch a.ID {
			case "ssh-known-hosts":
				return adoptClass{source: "ssh/known_hosts", tags: []string{"ssh"}}, true
			case "ssh-allowed-signers":
				return adoptClass{source: "ssh/allowed_signers", tags: []string{"ssh"}}, true
			case "ssh":
				continue // directory, not a file
			default:
				return adoptClass{
					source: path.RelPath("ssh/" + strings.TrimPrefix(a.ID, "ssh-")),
					tags:   []string{"ssh"},
				}, true
			}
		}
	}
	if apps, err := p.TerminalConfigs(ctx); err == nil {
		for _, a := range apps {
			if a.Path.Key() == key {
				return adoptClass{source: "windows/terminal/settings.json", tags: []string{"terminal"}}, true
			}
		}
	}
	if apps, err := p.WSLConfigs(ctx); err == nil {
		for _, a := range apps {
			if a.Path.Key() == key && a.Kind == "file" {
				return adoptClass{source: path.RelPath("windows/wsl/" + a.ID), tags: []string{"wsl"}}, true
			}
		}
	}
	return adoptClass{}, false
}

func fallbackAddSource(target, home path.AbsPath) adoptClass {
	base := target.Base()
	rel := relToHome(target, home)
	lowerRel := strings.ToLower(rel)
	lowerBase := strings.ToLower(base)

	// Git.
	switch lowerRel {
	case ".gitconfig":
		return adoptClass{source: "git/gitconfig", tags: []string{"git"}}
	case ".config/git/ignore":
		return adoptClass{source: "git/gitignore-global", tags: []string{"git"}}
	case ".gitattributes":
		return adoptClass{source: "git/gitattributes", tags: []string{"git"}}
	}
	if rest, ok := underDir(lowerRel, ".config/git"); ok && rest != "" {
		return adoptClass{source: path.RelPath("git/" + rest), tags: []string{"git"}}
	}

	// Shells (static names; platform discovery handles non-default homes).
	if id, ok := shellIDs[lowerRel]; ok {
		return adoptClass{source: path.RelPath("shell/" + id), tags: []string{"shell"}}
	}

	// SSH and WSL.
	if strings.HasPrefix(lowerRel, ".ssh/") {
		rest := strings.TrimPrefix(lowerRel, ".ssh/")
		tag := []string{"ssh"}
		switch {
		case rest == "config":
			return adoptClass{source: "ssh/config", tags: tag}
		case rest == "known_hosts":
			return adoptClass{source: "ssh/known_hosts", tags: tag}
		case rest == "allowed_signers":
			return adoptClass{source: "ssh/allowed_signers", tags: tag}
		case strings.HasPrefix(rest, "config.d/"):
			return adoptClass{source: path.RelPath("ssh/config.d/" + strings.TrimPrefix(rest, "config.d/")), tags: tag}
		}
		return adoptClass{
			source: path.RelPath("ssh/" + sourceName(base)),
			tags:   tag,
			secret: isPrivateKeyName(lowerBase),
		}
	}
	if rest, ok := underDir(lowerRel, ".wslconfig.d"); ok && rest != "" {
		return adoptClass{source: path.RelPath("windows/wsl/wslconfig-d/" + rest), tags: []string{"wsl"}}
	}

	// Windows Terminal stores settings under a package-family directory.
	if strings.Contains(lowerRel, "/packages/microsoft.windowsterminal") &&
		strings.HasSuffix(lowerRel, "/localstate/settings.json") {
		return adoptClass{source: "windows/terminal/settings.json", tags: []string{"terminal"}}
	}

	// Editors whose file targets scan maps to a single source.
	if lowerRel == ".vimrc" {
		return adoptClass{source: "editor/vim", tags: []string{"editor"}}
	}
	for _, ed := range []struct {
		prefix string
		id     string
	}{
		{".config/code/user", "vscode"},
		{".config/code - insiders/user", "vscode-insiders"},
		{".config/cursor/user", "cursor"},
		{".config/vscodium/user", "vscodium"},
		{".config/nvim", "nvim"},
		{".config/zed", "zed"},
		{".config/sublime-text/packages/user", "sublime"},
		{".config/emacs.d", "emacs"},
		{".vim", "vim"},
		{".emacs.d", "emacs"},
		{"appdata/roaming/code/user", "vscode"},
		{"appdata/roaming/code - insiders/user", "vscode-insiders"},
		{"appdata/roaming/cursor/user", "cursor"},
		{"appdata/roaming/vscodium/user", "vscodium"},
		{"appdata/local/nvim", "nvim"},
		{"appdata/roaming/zed", "zed"},
		{"appdata/roaming/sublime text/packages/user", "sublime"},
	} {
		if rest, ok := underDir(lowerRel, ed.prefix); ok {
			name := base
			if rest != "" {
				name = rest
			}
			return adoptClass{source: path.RelPath("editor/" + ed.id + "/" + name), tags: []string{"editor"}}
		}
	}

	// Secrets, then a neutral bucket for everything else.
	if looksSecret(lowerRel, lowerBase) {
		return adoptClass{source: path.RelPath("secrets/" + sourceName(base)), tags: []string{"secrets"}, secret: true}
	}
	return adoptClass{source: path.RelPath("misc/" + sourceName(base))}
}

// sourceName drops the leading dot from dotfile names, matching scan's ids
// (.npmrc -> npmrc, .gitconfig -> gitconfig).
func sourceName(base string) string {
	name := strings.TrimLeft(base, ".")
	if name == "" {
		return "config"
	}
	return name
}

var shellIDs = map[string]string{
	".bashrc":                          "bashrc",
	".bash_profile":                    "bash_profile",
	".profile":                         "profile",
	".bash_aliases":                    "bash_aliases",
	".zshrc":                           "zshrc",
	".zprofile":                        "zprofile",
	".zshenv":                          "zshenv",
	".config/fish/config.fish":         "fish_config",
	".inputrc":                         "inputrc",
	".tmux.conf":                       "tmux",
	".config/starship.toml":            "starship",
	".wslconfig":                       "wslconfig",
	"documents/powershell/profile.ps1": "pwsh_profile_allhosts",
	"documents/powershell/microsoft.powershell_profile.ps1":        "pwsh_profile",
	"documents/windowspowershell/profile.ps1":                      "powershell5_profile_allhosts",
	"documents/windowspowershell/microsoft.powershell_profile.ps1": "powershell5_profile",
}

// relToHome returns the forward-slash path below home, or the absolute path
// without its root separator when the target is outside home.
func relToHome(target, home path.AbsPath) string {
	if rel, err := target.RelTo(home); err == nil && rel.Valid() {
		return strings.TrimSuffix(string(rel), "/")
	}
	return strings.TrimPrefix(strings.TrimSuffix(target.String(), "/"), "/")
}

// underDir reports whether rel is prefix or lives below it, returning the
// remainder below the prefix.
func underDir(rel, prefix string) (string, bool) {
	if rel == prefix {
		return "", true
	}
	if strings.HasPrefix(rel, prefix+"/") {
		return strings.TrimPrefix(rel, prefix+"/"), true
	}
	return "", false
}

func isPrivateKeyName(lowerBase string) bool {
	if strings.HasPrefix(lowerBase, "id_") {
		return true
	}
	for _, ext := range []string{".pem", ".ppk", ".key", ".p12", ".pfx"} {
		if strings.HasSuffix(lowerBase, ext) {
			return true
		}
	}
	return false
}

func looksSecret(lowerRel, lowerBase string) bool {
	switch lowerBase {
	case ".npmrc", ".netrc", ".pypirc", ".pgpass", ".git-credentials",
		"credentials", "hosts.yml", "auth.json", "application_default_credentials.json":
		return true
	}
	if strings.HasPrefix(lowerBase, ".env") {
		return true
	}
	if strings.HasSuffix(lowerBase, ".secret") || isPrivateKeyName(lowerBase) {
		return true
	}
	switch lowerRel {
	case ".aws/credentials", ".docker/config.json", ".config/gh/hosts.yml", ".kube/config":
		return true
	}
	return false
}
