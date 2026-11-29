package scan

import (
	"context"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
)

func defaultDetectors() []Detector {
	return []Detector{
		gitDetector{},
		shellDetector{},
		editorDetector{},
		sshDetector{},
		terminalDetector{},
		wslDetector{},
	}
}

// --- git ------------------------------------------------------------------

type gitDetector struct{}

func (gitDetector) ID() string { return "git" }
func (gitDetector) OSes() []platform.OS {
	return []platform.OS{platform.Linux, platform.Windows}
}

func (gitDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	var out []Candidate
	for _, spec := range []struct {
		id   string
		path path.AbsPath
		kind string
	}{
		{"gitconfig", env.Home.Join(".gitconfig"), manifest.KindFile},
		{"gitignore-global", env.Home.Join(".config/git/ignore"), manifest.KindFile},
		{"gitattributes", env.Home.Join(".gitattributes"), manifest.KindFile},
	} {
		if exists(ctx, env.FS, spec.path) {
			out = append(out, Candidate{
				ID: spec.id, Source: path.RelPath("git/" + spec.id), Target: spec.path,
				Kind: spec.kind, Managed: true, Confidence: High,
			})
		}
	}
	return out, nil
}

// --- shell ----------------------------------------------------------------

type shellDetector struct{}

func (shellDetector) ID() string { return "shell" }
func (shellDetector) OSes() []platform.OS {
	return []platform.OS{platform.Linux, platform.Windows}
}

func (shellDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	configs, err := env.Platform.ShellConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, c := range configs {
		if !c.Exists {
			continue
		}
		out = append(out, Candidate{
			ID: c.ID, Source: path.RelPath("shell/" + c.ID), Target: c.Path,
			Kind: manifest.KindFile, Managed: true, Confidence: High,
			Note: "detected via " + c.Detected,
		})
	}
	return out, nil
}

// --- editors --------------------------------------------------------------

type editorDetector struct{}

func (editorDetector) ID() string { return "editor" }
func (editorDetector) OSes() []platform.OS {
	return []platform.OS{platform.Linux, platform.Windows}
}

func (editorDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	apps, err := env.Platform.EditorConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, app := range apps {
		kind := manifest.KindFile
		if app.Kind == "dir" {
			kind = manifest.KindTree
		}
		out = append(out, Candidate{
			ID: app.ID, Source: path.RelPath("editor/" + app.ID), Target: app.Path,
			Kind: kind, Managed: true, Confidence: High,
		})
	}
	return out, nil
}

// --- ssh ------------------------------------------------------------------

type sshDetector struct{}

func (sshDetector) ID() string { return "ssh" }
func (sshDetector) OSes() []platform.OS {
	return []platform.OS{platform.Linux, platform.Windows}
}

func (sshDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	apps, err := env.Platform.SSHConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	var sshDir path.AbsPath
	for _, app := range apps {
		switch app.ID {
		case "ssh":
			sshDir = app.Path
			continue
		case "ssh-known-hosts":
			out = append(out, Candidate{ID: "ssh-known-hosts", Source: "ssh/known_hosts",
				Target: app.Path, Confidence: High, Note: "machine-specific; usually not committed"})
			continue
		case "ssh-allowed-signers":
			out = append(out, Candidate{ID: "ssh-allowed-signers", Source: "ssh/allowed_signers",
				Target: app.Path, Managed: true, Confidence: High})
			continue
		case "ssh-config-d":
			out = append(out, Candidate{ID: "ssh-config-d", Source: "ssh/config.d",
				Target: app.Path, Kind: manifest.KindTree, Managed: true, Confidence: Medium})
			continue
		}
		id := strings.TrimPrefix(app.ID, "ssh-")
		out = append(out, Candidate{ID: app.ID, Source: path.RelPath("ssh/" + id),
			Target: app.Path, Managed: true, Confidence: High})
	}
	if sshDir != "" {
		keys, err := privateKeys(ctx, env, sshDir)
		if err == nil {
			out = append(out, keys...)
		}
	}
	return out, nil
}

// privateKeys finds SSH private keys. They are proposed encrypted, and are not
// written unless scan.include_private_keys is true.
func privateKeys(ctx context.Context, env Env, sshDir path.AbsPath) ([]Candidate, error) {
	entries, err := env.FS.ReadDir(ctx, sshDir)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, e := range entries {
		if e.Kind != fs.KindFile {
			continue
		}
		name := e.Name
		if strings.HasSuffix(name, ".pub") || name == "authorized_keys" || name == "known_hosts" {
			continue
		}
		isPrivate := strings.HasPrefix(name, "id_") ||
			strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".ppk")
		if !isPrivate {
			continue
		}
		managed := env.Cfg.IncludePrivateKeys
		note := "private key: encrypted, commit only if you understand the risk"
		if !managed {
			note = "private key detected; not included (set scan.include_private_keys = true to manage)"
		}
		out = append(out, Candidate{
			ID: "ssh-key-" + name, Source: path.RelPath("ssh/" + name + ".age"),
			Target: e.Path, Encrypted: true, Managed: managed,
			Confidence: High, Note: note,
		})
	}
	return out, nil
}

// --- windows terminal -----------------------------------------------------

type terminalDetector struct{}

func (terminalDetector) ID() string          { return "terminal" }
func (terminalDetector) OSes() []platform.OS { return []platform.OS{platform.Windows} }

func (terminalDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	apps, err := env.Platform.TerminalConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, app := range apps {
		out = append(out, Candidate{
			ID: "windows-terminal", Source: "windows/terminal/settings.json", Managed: true,
			Target: app.Path, Confidence: High,
		})
	}
	return out, nil
}

// --- WSL (read-only detection) -------------------------------------------

type wslDetector struct{}

func (wslDetector) ID() string          { return "wsl" }
func (wslDetector) OSes() []platform.OS { return []platform.OS{platform.Windows} }

func (wslDetector) Detect(ctx context.Context, env Env) ([]Candidate, error) {
	apps, err := env.Platform.WSLConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, app := range apps {
		kind := manifest.KindFile
		if app.Kind == "dir" {
			kind = manifest.KindTree
		}
		out = append(out, Candidate{
			ID: app.ID, Source: path.RelPath("windows/wsl/" + app.ID),
			Target: app.Path, Kind: kind, Managed: true, Confidence: Medium,
			Note: "WSL configuration",
		})
	}
	return out, nil
}

// --- helpers --------------------------------------------------------------

func exists(ctx context.Context, f fs.FS, p path.AbsPath) bool {
	_, err := f.Lstat(ctx, p)
	return err == nil
}

// ignored matches doublestar globs against both the absolute target and its
// tilde-relative form.
func ignored(globs []string, target, home path.AbsPath) bool {
	if len(globs) == 0 {
		return false
	}
	candidates := []string{target.String()}
	if rel, err := target.RelTo(home); err == nil && rel.Valid() {
		candidates = append(candidates, "~"+string(path.Sep)+string(rel))
	}
	for _, g := range globs {
		for _, c := range candidates {
			if ok, err := doublestar.Match(g, c); err == nil && ok {
				return true
			}
		}
	}
	return false
}
