// Package manifest defines, validates, and resolves dotctl's manifest.toml.
//
// The on-disk schema is documented in ARCHITECTURE.md §6; the Go structs here
// mirror it one-to-one. Resolution (profiles, OS overlays, path expansion)
// produces a Resolved value that the rest of the program consumes; nothing
// below this package ever reads raw TOML fields.
package manifest

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dotctl/dotctl/internal/path"
)

// SchemaVersion is the manifest schema this build understands.
const SchemaVersion = 1

// Link strategies.
const (
	LinkAuto     = "auto"
	LinkSymlink  = "symlink"
	LinkHardlink = "hardlink"
	LinkCopy     = "copy"
)

// Conflict policies.
const (
	ConflictAbort     = "abort"
	ConflictKeep      = "keep"
	ConflictOverwrite = "overwrite"
)

// Kinds of managed entries.
const (
	KindFile = "file"
	KindTree = "tree"
)

// Manifest is the root of manifest.toml.
type Manifest struct {
	Schema         int                     `toml:"schema"`
	Name           string                  `toml:"name,omitempty"`
	DefaultProfile string                  `toml:"default_profile,omitempty"`
	Settings       *Settings               `toml:"settings,omitempty"`
	Paths          *Paths                  `toml:"paths,omitempty"`
	Scan           *ScanConfig             `toml:"scan,omitempty"`
	Secrets        *Secrets                `toml:"secrets,omitempty"`
	Dotfiles       []Dotfile               `toml:"dotfiles,omitempty"`
	Packages       map[string]PackageGroup `toml:"packages,omitempty"`
	Profiles       map[string]Profile      `toml:"profiles,omitempty"`
	Scripts        []Script                `toml:"scripts,omitempty"`
}

// Settings are global behaviour switches.
type Settings struct {
	BackupKeep          int    `toml:"backup_keep,omitempty"`
	LinkStrategy        string `toml:"link_strategy,omitempty"`
	OnConflict          string `toml:"on_conflict,omitempty"`
	PackageTimeout      string `toml:"package_timeout,omitempty"`
	StrictPackages      bool   `toml:"strict_packages,omitempty"`
	Newline             string `toml:"newline,omitempty"`
	BackupSecretTargets bool   `toml:"backup_secret_targets,omitempty"`
}

// Paths overrides default locations.
type Paths struct {
	ConfigDir string `toml:"config_dir,omitempty"`
	StateDir  string `toml:"state_dir,omitempty"`
}

// ScanConfig controls automatic discovery.
type ScanConfig struct {
	Include            []string `toml:"include,omitempty"`
	Ignore             []string `toml:"ignore,omitempty"`
	ExtraPaths         []string `toml:"extra_paths,omitempty"`
	MaxDepth           int      `toml:"max_depth,omitempty"`
	IncludePrivateKeys bool     `toml:"include_private_keys,omitempty"`
}

// Secrets configures age encryption.
type Secrets struct {
	IdentityFile string      `toml:"identity_file,omitempty"`
	Vault        string      `toml:"vault,omitempty"`
	Recipients   []string    `toml:"recipients,omitempty"`
	Passphrase   bool        `toml:"passphrase,omitempty"`
	Refs         []SecretRef `toml:"refs,omitempty"`
}

// SecretRef names a secret stored in the vault.
type SecretRef struct {
	Name        string `toml:"name"`
	Key         string `toml:"key,omitempty"`
	Description string `toml:"description,omitempty"`
	Required    bool   `toml:"required,omitempty"`
}

// Dotfile is one managed file or directory tree.
type Dotfile struct {
	ID        string     `toml:"id,omitempty"`
	Source    string     `toml:"source"`
	Target    string     `toml:"target"`
	Kind      string     `toml:"kind,omitempty"`
	Templated bool       `toml:"templated,omitempty"`
	Encrypted bool       `toml:"encrypted,omitempty"`
	Mode      string     `toml:"mode,omitempty"`
	Link      string     `toml:"link,omitempty"`
	Profiles  []string   `toml:"profiles,omitempty"`
	Tags      []string   `toml:"tags,omitempty"`
	Enabled   *bool      `toml:"enabled,omitempty"`
	Newline   string     `toml:"newline,omitempty"`
	Linux     *OSOverlay `toml:"linux,omitempty"`
	Windows   *OSOverlay `toml:"windows,omitempty"`
}

// OSOverlay overrides fields for one operating system.
type OSOverlay struct {
	Source    string    `toml:"source,omitempty"`
	Target    string    `toml:"target,omitempty"`
	Kind      string    `toml:"kind,omitempty"`
	Templated *bool     `toml:"templated,omitempty"`
	Encrypted *bool     `toml:"encrypted,omitempty"`
	Mode      string    `toml:"mode,omitempty"`
	Link      string    `toml:"link,omitempty"`
	Enabled   *bool     `toml:"enabled,omitempty"`
	Newline   string    `toml:"newline,omitempty"`
	Requires  *Requires `toml:"requires,omitempty"`
}

// Requires gates an entry on machine capabilities.
type Requires struct {
	Admin   bool `toml:"admin,omitempty"`
	DevMode bool `toml:"dev_mode,omitempty"`
}

// PackageGroup is one package manager's declarations.
type PackageGroup struct {
	Packages []string      `toml:"packages,omitempty"`
	Specs    []PackageSpec `toml:"specs,omitempty"`
}

// PackageSpec is a detailed package declaration.
type PackageSpec struct {
	Name        string   `toml:"name"`
	Version     string   `toml:"version,omitempty"`
	Optional    bool     `toml:"optional,omitempty"`
	Profiles    []string `toml:"profiles,omitempty"`
	InstallArgs []string `toml:"install_args,omitempty"`
}

// Profile is a named overlay.
type Profile struct {
	Description    string              `toml:"description,omitempty"`
	Extends        string              `toml:"extends,omitempty"`
	Variables      map[string]any      `toml:"variables,omitempty"`
	ExcludeTags    []string            `toml:"exclude_tags,omitempty"`
	LinkStrategy   string              `toml:"link_strategy,omitempty"`
	StrictPackages *bool               `toml:"strict_packages,omitempty"`
	Packages       map[string][]string `toml:"packages,omitempty"`
	Dotfiles       ProfileDotfiles     `toml:"dotfiles,omitempty"`
	Vars           map[string]string   `toml:"vars,omitempty"` // deprecated alias for Variables
}

// ProfileDotfiles filters entries by id glob.
type ProfileDotfiles struct {
	Include   []string `toml:"include,omitempty"`
	Exclude   []string `toml:"exclude,omitempty"`
	ExtraTags []string `toml:"extra_tags,omitempty"`
}

// Script is an optional post-apply hook.
type Script struct {
	ID          string   `toml:"id"`
	Run         string   `toml:"run"`
	Shell       string   `toml:"shell,omitempty"`
	RunOnChange bool     `toml:"run_onchange,omitempty"`
	Profiles    []string `toml:"profiles,omitempty"`
}

// Entry is a fully resolved dotfile entry.
type Entry struct {
	ID        string
	Source    path.RelPath
	Target    path.AbsPath
	Kind      string
	Templated bool
	Encrypted bool
	Mode      os.FileMode
	Link      string
	Tags      []string
	Newline   string
	Requires  Requires
}

// Resolved is the result of applying profiles, OS overlays, and defaults.
type Resolved struct {
	Manifest *Manifest
	Profile  string
	OS       string
	Entries  []Entry
	Packages map[string]PackageGroup
	Scripts  []Script
	Vars     map[string]any
	Settings Settings
	Secrets  Secrets
	Warnings []string
}

// EffectiveSettings returns settings with defaults applied.
func (m *Manifest) EffectiveSettings() Settings {
	s := Settings{
		BackupKeep:     10,
		LinkStrategy:   LinkAuto,
		OnConflict:     ConflictAbort,
		PackageTimeout: "15m",
		Newline:        "preserve",
	}
	if m.Settings == nil {
		return s
	}
	if m.Settings.BackupKeep > 0 {
		s.BackupKeep = m.Settings.BackupKeep
	}
	if m.Settings.LinkStrategy != "" {
		s.LinkStrategy = m.Settings.LinkStrategy
	}
	if m.Settings.OnConflict != "" {
		s.OnConflict = m.Settings.OnConflict
	}
	if m.Settings.PackageTimeout != "" {
		s.PackageTimeout = m.Settings.PackageTimeout
	}
	if m.Settings.Newline != "" {
		s.Newline = m.Settings.Newline
	}
	s.StrictPackages = m.Settings.StrictPackages
	s.BackupSecretTargets = m.Settings.BackupSecretTargets
	return s
}

// PackageTimeout parses the package timeout setting.
func (s Settings) PackageTimeoutDuration() (time.Duration, error) {
	if s.PackageTimeout == "" {
		return 15 * time.Minute, nil
	}
	d, err := time.ParseDuration(s.PackageTimeout)
	if err != nil {
		return 0, fmt.Errorf("settings.package_timeout: %w", err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("settings.package_timeout must be positive")
	}
	return d, nil
}

// EffectiveProfile returns the profile to use, honouring the override.
func (m *Manifest) EffectiveProfile(override string) string {
	if override != "" {
		return override
	}
	if m.DefaultProfile != "" {
		return m.DefaultProfile
	}
	return "personal"
}

// ParseMode parses an octal mode string.
func ParseMode(s string, def os.FileMode) (os.FileMode, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	s = strings.TrimPrefix(s, "0o")
	s = strings.TrimPrefix(s, "0")
	if s == "" {
		return 0, nil
	}
	var mode os.FileMode
	for _, r := range s {
		if r < '0' || r > '7' {
			return 0, fmt.Errorf("invalid octal mode %q: digit %q", s, r)
		}
		mode = mode*8 + os.FileMode(r-'0')
	}
	if mode > 0o777 {
		return 0, fmt.Errorf("invalid mode %q: must be within 0777", s)
	}
	return mode, nil
}

// HasTag reports whether tags contains want.
func HasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}
