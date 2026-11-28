package manifest

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/dotctl/dotctl/internal/path"
)

// ResolveOptions are the environment inputs for resolution.
type ResolveOptions struct {
	// Profile overrides default_profile. Empty means use the manifest default.
	Profile string
	// OS is "linux" or "windows".
	OS string
	// Home is the user's home directory.
	Home path.AbsPath
	// Lookup resolves environment variables for target expansion.
	Lookup func(string) (string, bool)
	// Vars are additional template variables from --var.
	Vars map[string]string
}

// Resolve applies profiles, OS overlays, and defaults, producing the effective
// machine state described by the manifest.
func Resolve(m *Manifest, opts ResolveOptions) (*Resolved, error) {
	if opts.OS != "linux" && opts.OS != "windows" {
		return nil, fmt.Errorf("manifest: unsupported OS %q", opts.OS)
	}
	if opts.Lookup == nil {
		opts.Lookup = func(string) (string, bool) { return "", false }
	}
	profile := m.EffectiveProfile(opts.Profile)
	chain, err := m.profileChain(profile)
	if err != nil {
		return nil, err
	}

	settings := m.EffectiveSettings()
	vars := map[string]any{}
	excludeTags := map[string]bool{}
	var includeGlobs, excludeGlobs []string

	for _, p := range chain {
		for k, v := range p.Variables {
			vars[k] = v
		}
		// Deprecated string-only variable map.
		for k, v := range p.Vars {
			if _, exists := vars[k]; !exists {
				vars[k] = v
			}
		}
		for _, t := range p.ExcludeTags {
			excludeTags[t] = true
		}
		includeGlobs = append(includeGlobs, p.Dotfiles.Include...)
		excludeGlobs = append(excludeGlobs, p.Dotfiles.Exclude...)
		if p.LinkStrategy != "" {
			settings.LinkStrategy = p.LinkStrategy
		}
		if p.StrictPackages != nil {
			settings.StrictPackages = *p.StrictPackages
		}
	}
	for k, v := range opts.Vars {
		vars[k] = v
	}

	env := path.Env{Home: opts.Home.Native(), Lookup: opts.Lookup}
	resolved := &Resolved{
		Manifest: m,
		Profile:  profile,
		OS:       opts.OS,
		Vars:     vars,
		Settings: settings,
	}
	if m.Secrets != nil {
		resolved.Secrets = *m.Secrets
	}

	targets := map[string]string{}
	for _, d := range m.Dotfiles {
		id := EffectiveID(d)
		if len(d.Profiles) > 0 && !containsString(d.Profiles, profile) {
			continue
		}
		if entryTagsExcluded(d.Tags, excludeTags) {
			continue
		}
		if len(includeGlobs) > 0 && !matchesAny(includeGlobs, id) {
			continue
		}
		if matchesAny(excludeGlobs, id) {
			continue
		}

		ov := overlayFor(d, opts.OS)
		enabled := d.Enabled
		if ov != nil && ov.Enabled != nil {
			enabled = ov.Enabled
		}
		if enabled != nil && !*enabled {
			continue
		}

		entry := Entry{
			ID:        id,
			Source:    path.RelPath(strings.ReplaceAll(d.Source, `\`, "/")),
			Kind:      d.Kind,
			Templated: d.Templated,
			Encrypted: d.Encrypted,
			Link:      d.Link,
			Tags:      append([]string(nil), d.Tags...),
			Newline:   d.Newline,
		}
		target := d.Target
		if ov != nil {
			if ov.Source != "" {
				entry.Source = path.RelPath(strings.ReplaceAll(ov.Source, `\`, "/"))
			}
			if ov.Target != "" {
				target = ov.Target
			}
			if ov.Kind != "" {
				entry.Kind = ov.Kind
			}
			if ov.Templated != nil {
				entry.Templated = *ov.Templated
			}
			if ov.Encrypted != nil {
				entry.Encrypted = *ov.Encrypted
			}
			if ov.Link != "" {
				entry.Link = ov.Link
			}
			if ov.Newline != "" {
				entry.Newline = ov.Newline
			}
			if ov.Requires != nil {
				entry.Requires = *ov.Requires
			}
		}

		if !entry.Source.Valid() {
			return nil, fmt.Errorf("dotfiles.%s: invalid source %q (must be a relative path inside the repo)", id, entry.Source)
		}
		entry.Templated = entry.Templated || strings.HasSuffix(string(entry.Source), ".tmpl")
		entry.Encrypted = entry.Encrypted || strings.HasSuffix(string(entry.Source), ".age")

		if entry.Kind == "" {
			entry.Kind = KindFile
		}
		switch entry.Kind {
		case KindFile, KindTree:
		default:
			return nil, fmt.Errorf("dotfiles.%s: invalid kind %q", id, entry.Kind)
		}

		if entry.Link == "" {
			entry.Link = settings.LinkStrategy
		}
		switch entry.Link {
		case LinkAuto, LinkSymlink, LinkHardlink, LinkCopy:
		default:
			return nil, fmt.Errorf("dotfiles.%s: invalid link %q", id, entry.Link)
		}

		modeStr := d.Mode
		if ov != nil && ov.Mode != "" {
			modeStr = ov.Mode
		}
		defaultMode := os.FileMode(0o644)
		if entry.Kind == KindTree {
			defaultMode = 0o755
		}
		mode, err := ParseMode(modeStr, defaultMode)
		if err != nil {
			return nil, fmt.Errorf("dotfiles.%s: %w", id, err)
		}
		entry.Mode = mode

		if entry.Newline == "" {
			entry.Newline = settings.Newline
		}
		switch entry.Newline {
		case "preserve", "lf", "crlf":
		default:
			return nil, fmt.Errorf("dotfiles.%s: invalid newline %q", id, entry.Newline)
		}

		abs, err := path.Expand(path.ExtPath(target), env)
		if err != nil {
			return nil, fmt.Errorf("dotfiles.%s: target: %w", id, err)
		}
		entry.Target = abs
		if prev, ok := targets[abs.Key()]; ok {
			return nil, fmt.Errorf("dotfiles.%s and dotfiles.%s both target %s", prev, id, abs)
		}
		targets[abs.Key()] = id

		resolved.Entries = append(resolved.Entries, entry)
	}

	resolved.Packages = mergePackages(m, chain, profile)
	resolved.Scripts = filterScripts(m.Scripts, profile)
	return resolved, nil
}

func (m *Manifest) profileChain(name string) ([]Profile, error) {
	if len(m.Profiles) == 0 {
		if name == "" || name == "personal" {
			return nil, nil
		}
		return nil, fmt.Errorf("profile %q not found (manifest defines no profiles)", name)
	}
	var chain []Profile
	seen := map[string]bool{}
	cur := name
	for cur != "" {
		if seen[cur] {
			return nil, fmt.Errorf("profile %q: extends cycle", cur)
		}
		seen[cur] = true
		p, ok := m.Profiles[cur]
		if !ok {
			return nil, fmt.Errorf("profile %q not found", cur)
		}
		chain = append([]Profile{p}, chain...)
		cur = p.Extends
	}
	return chain, nil
}

func overlayFor(d Dotfile, osName string) *OSOverlay {
	if osName == "windows" {
		return d.Windows
	}
	return d.Linux
}

func entryTagsExcluded(tags []string, excluded map[string]bool) bool {
	for _, t := range tags {
		if excluded[t] {
			return true
		}
	}
	return false
}

func matchesAny(globs []string, s string) bool {
	for _, g := range globs {
		if ok, err := doublestar.Match(g, s); err == nil && ok {
			return true
		}
	}
	return false
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func hasSpec(specs []PackageSpec, name string) bool {
	for _, s := range specs {
		if s.Name == name {
			return true
		}
	}
	return false
}

func mergePackages(m *Manifest, chain []Profile, profile string) map[string]PackageGroup {
	out := make(map[string]PackageGroup, len(m.Packages))
	for name, g := range m.Packages {
		out[name] = PackageGroup{
			Packages: append([]string(nil), g.Packages...),
			Specs:    append([]PackageSpec(nil), g.Specs...),
		}
	}
	for _, p := range chain {
		for manager, names := range p.Packages {
			g := out[manager]
			for _, n := range names {
				if containsString(g.Packages, n) || hasSpec(g.Specs, n) {
					continue
				}
				g.Packages = append(g.Packages, n)
			}
			out[manager] = g
		}
	}
	for manager, g := range out {
		filtered := g.Specs[:0]
		for _, spec := range g.Specs {
			if len(spec.Profiles) > 0 && !containsString(spec.Profiles, profile) {
				continue
			}
			filtered = append(filtered, spec)
		}
		g.Specs = filtered
		out[manager] = g
	}
	return out
}

func filterScripts(scripts []Script, profile string) []Script {
	var out []Script
	for _, s := range scripts {
		if len(s.Profiles) > 0 && !containsString(s.Profiles, profile) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// ManagerNames returns the sorted manager names present in the resolution.
func (r *Resolved) ManagerNames() []string {
	names := make([]string, 0, len(r.Packages))
	for name := range r.Packages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// SourceSet returns the unique sources that must exist in the repo.
func (r *Resolved) SourceSet() []path.RelPath {
	seen := map[string]bool{}
	var out []path.RelPath
	for _, e := range r.Entries {
		key := string(e.Source)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e.Source)
	}
	return out
}
