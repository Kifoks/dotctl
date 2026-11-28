package manifest

import (
	"errors"
	"fmt"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/dotctl/dotctl/internal/path"
)

// Validate checks structural invariants. Path existence and duplicate target
// detection happen during Resolve, where the environment is known.
func (m *Manifest) Validate() error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	if m.DefaultProfile != "" {
		if _, ok := m.Profiles[m.DefaultProfile]; !ok && len(m.Profiles) > 0 {
			add("default_profile %q does not exist in [profiles]", m.DefaultProfile)
		}
	}

	ids := map[string]int{}
	for i, d := range m.Dotfiles {
		where := fmt.Sprintf("dotfiles[%d]", i)
		id := EffectiveID(d)
		if first, ok := ids[id]; ok {
			add("%s: duplicate id %q (also dotfiles[%d]); set a unique `id`", where, id, first)
		} else {
			ids[id] = i
		}
		if id == "" {
			add("%s: empty id", where)
		}
		if err := validateEntry(where, d); err != nil {
			add("%s: %v", where, err)
		}
	}

	for name, prof := range m.Profiles {
		if prof.Extends != "" {
			if _, ok := m.Profiles[prof.Extends]; !ok {
				add("profiles.%s: extends unknown profile %q", name, prof.Extends)
			}
		}
		if err := checkProfileCycle(m.Profiles, name); err != nil {
			add("profiles.%s: %v", name, err)
		}
		for _, g := range prof.Dotfiles.Include {
			if _, err := doublestar.Match(g, "x"); err != nil {
				add("profiles.%s: invalid include glob %q: %v", name, g, err)
			}
		}
		for _, g := range prof.Dotfiles.Exclude {
			if _, err := doublestar.Match(g, "x"); err != nil {
				add("profiles.%s: invalid exclude glob %q: %v", name, g, err)
			}
		}
	}

	hasEncrypted := false
	for _, d := range m.Dotfiles {
		if d.Encrypted || strings.HasSuffix(d.Source, ".age") {
			hasEncrypted = true
		}
		if d.Windows != nil && (d.Windows.Encrypted != nil && *d.Windows.Encrypted) {
			hasEncrypted = true
		}
		if d.Linux != nil && (d.Linux.Encrypted != nil && *d.Linux.Encrypted) {
			hasEncrypted = true
		}
	}
	if hasEncrypted {
		if m.Secrets == nil {
			add("encrypted entries require a [secrets] section")
		} else if len(m.Secrets.Recipients) == 0 && !m.Secrets.Passphrase {
			add("[secrets]: encrypted entries need at least one recipient or passphrase = true")
		}
	}
	if m.Secrets != nil {
		for i, r := range m.Secrets.Recipients {
			if !strings.HasPrefix(r, "age1") {
				add("secrets.recipients[%d]: %q is not an age recipient (must start with age1)", i, r)
			}
		}
		names := map[string]bool{}
		for i, ref := range m.Secrets.Refs {
			if strings.TrimSpace(ref.Name) == "" {
				add("secrets.refs[%d]: empty name", i)
				continue
			}
			if names[ref.Name] {
				add("secrets.refs[%d]: duplicate secret name %q", i, ref.Name)
			}
			names[ref.Name] = true
		}
	}

	for manager, group := range m.Packages {
		if strings.TrimSpace(manager) == "" {
			add("packages: empty manager name")
		}
		seen := map[string]bool{}
		for _, name := range group.Packages {
			if strings.TrimSpace(name) == "" {
				add("packages.%s: empty package name", manager)
				continue
			}
			if strings.ContainsAny(name, " \t") {
				add("packages.%s: package %q contains whitespace", manager, name)
			}
			if seen[name] {
				add("packages.%s: duplicate package %q", manager, name)
			}
			seen[name] = true
		}
		for i, spec := range group.Specs {
			if strings.TrimSpace(spec.Name) == "" {
				add("packages.%s.specs[%d]: empty name", manager, i)
			}
			if seen[spec.Name] {
				add("packages.%s: package %q declared twice (packages and specs)", manager, spec.Name)
			}
			seen[spec.Name] = true
		}
	}

	for i, s := range m.Scripts {
		if strings.TrimSpace(s.ID) == "" {
			add("scripts[%d]: empty id", i)
		}
		if strings.TrimSpace(s.Run) == "" {
			add("scripts[%d]: empty run command", i)
		}
		switch s.Shell {
		case "", "auto", "sh", "bash", "zsh", "pwsh", "powershell":
		default:
			add("scripts[%d]: unsupported shell %q", i, s.Shell)
		}
	}

	if m.Settings != nil {
		if _, err := m.EffectiveSettings().PackageTimeoutDuration(); err != nil {
			add("%v", err)
		}
		switch m.Settings.LinkStrategy {
		case "", LinkAuto, LinkSymlink, LinkHardlink, LinkCopy:
		default:
			add("settings.link_strategy: invalid value %q", m.Settings.LinkStrategy)
		}
		switch m.Settings.OnConflict {
		case "", ConflictAbort, ConflictKeep, ConflictOverwrite:
		default:
			add("settings.on_conflict: invalid value %q", m.Settings.OnConflict)
		}
		switch m.Settings.Newline {
		case "", "preserve", "lf", "crlf":
		default:
			add("settings.newline: invalid value %q", m.Settings.Newline)
		}
	}

	return errors.Join(errs...)
}

func validateEntry(where string, d Dotfile) error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	if strings.TrimSpace(d.Source) == "" {
		add("empty source")
	}
	if strings.TrimSpace(d.Target) == "" {
		add("empty target")
	}
	if err := validateFields("", d.Kind, d.Link, d.Mode, d.Newline); err != nil {
		add("%v", err)
	}
	for _, ov := range []struct {
		name string
		o    *OSOverlay
	}{{"linux", d.Linux}, {"windows", d.Windows}} {
		if ov.o == nil {
			continue
		}
		if ov.o.Target != "" && strings.TrimSpace(ov.o.Target) == "" {
			add("%s: empty target override", ov.name)
		}
		if err := validateFields(ov.name+".", ov.o.Kind, ov.o.Link, ov.o.Mode, ov.o.Newline); err != nil {
			add("%v", err)
		}
	}
	return errors.Join(errs...)
}

func validateFields(prefix, kind, link, mode, newline string) error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(prefix+format, args...))
	}
	switch kind {
	case "", KindFile, KindTree:
	default:
		add("invalid kind %q (want file or tree)", kind)
	}
	switch link {
	case "", LinkAuto, LinkSymlink, LinkHardlink, LinkCopy:
	default:
		add("invalid link %q (want auto, symlink, hardlink, or copy)", link)
	}
	if _, err := ParseMode(mode, 0o644); err != nil {
		add("invalid mode: %v", err)
	}
	switch newline {
	case "", "preserve", "lf", "crlf":
	default:
		add("invalid newline %q (want preserve, lf, or crlf)", newline)
	}
	return errors.Join(errs...)
}

func checkProfileCycle(profiles map[string]Profile, start string) error {
	seen := map[string]bool{}
	cur := start
	for cur != "" {
		if seen[cur] {
			return fmt.Errorf("extends cycle through %q", cur)
		}
		seen[cur] = true
		p, ok := profiles[cur]
		if !ok {
			return nil
		}
		cur = p.Extends
	}
	return nil
}

// EffectiveID returns the entry id, deriving one from the source when absent.
func EffectiveID(d Dotfile) string {
	if d.ID != "" {
		return d.ID
	}
	base := path.RelPath(strings.ReplaceAll(d.Source, `\`, "/")).String()
	base = strings.TrimSuffix(base, ".tmpl")
	base = strings.TrimSuffix(base, ".age")
	parts := strings.Split(base, "/")
	name := parts[len(parts)-1]
	if name == "" && len(parts) > 1 {
		name = parts[len(parts)-2]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-.")
}
