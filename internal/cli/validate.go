package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/template"
)

// validationIssue is one problem reported by `dotctl validate`, including
// checks that need the repository and the host environment.
type validationIssue struct {
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (i validationIssue) String() string {
	if i.Field == "" {
		return i.Message
	}
	return i.Field + ": " + i.Message
}

func newValidateCmd(cfg *Config) *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Check manifest.toml without applying it",
		Long: "Parse and validate manifest.toml without touching the system.\n" +
			"Reports every problem it can find, with line numbers where possible.\n" +
			"Exits 0 when the manifest is valid and 1 when problems are found.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runValidate(cmd.Context(), cfg)
		},
	}
}

func runValidate(ctx context.Context, cfg *Config) error {
	p, err := cfg.manifestPath(ctx)
	if err != nil {
		return hint(err, "run `dotctl init` to create a manifest, or pass --manifest PATH")
	}
	data, err := cfg.fsys.ReadFile(ctx, p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hintExit(2, "run `dotctl init` to create one, or pass --manifest PATH",
				"%s does not exist", p)
		}
		return hint(err, "check that the file is readable")
	}
	name := p.Base()
	if name == "" {
		name = manifest.FileName
	}

	checkIssues := manifest.Check(data)
	issues := make([]validationIssue, 0, len(checkIssues))
	for _, is := range checkIssues {
		issues = append(issues, validationIssue{
			Line: is.Line, Column: is.Column, Field: is.Field, Message: is.Message,
		})
	}

	// Semantic validation is only meaningful for a document that decoded.
	// TOML syntax failures already explain the problem and hide everything
	// else, so skip the extra passes in that case.
	if m, decErr := manifest.Decode(data); decErr == nil {
		issues = append(issues, hostValidationIssues(ctx, cfg, m)...)
	}

	if cfg.JSON {
		payload := map[string]any{
			"valid":    len(issues) == 0,
			"manifest": p.String(),
			"issues":   issues,
		}
		if err := cfg.printJSON(payload); err != nil {
			return err
		}
		if len(issues) > 0 {
			return &ExitError{Code: 1, Err: fmt.Errorf("%d problem(s) found", len(issues))}
		}
		return nil
	}

	if len(issues) == 0 {
		m, _ := cfg.loadManifest(ctx)
		dotfiles, profiles, managers := 0, 0, 0
		if m != nil {
			dotfiles, profiles, managers = len(m.Dotfiles), len(m.Profiles), len(m.Packages)
		}
		cfg.successf("%s is valid: %d dotfiles, %d profiles, %d package managers",
			name, dotfiles, profiles, managers)
		return nil
	}

	for _, is := range issues {
		line := ""
		if is.Line > 0 {
			line = fmt.Sprintf(":%d", is.Line)
			if is.Column > 0 {
				line += fmt.Sprintf(":%d", is.Column)
			}
		}
		_, _ = fmt.Fprintf(cfg.Err, "%s%s: %s\n", name, line, is.String())
	}
	_, _ = fmt.Fprintf(cfg.Err, "%s: %d problem(s) found\n", name, len(issues))
	return &ExitError{Code: 1, Err: fmt.Errorf("%d problem(s) found in %s", len(issues), name)}
}

// hostValidationIssues checks the things that need the repo or the current
// machine: target expansion, duplicate targets, and template syntax.
func hostValidationIssues(ctx context.Context, cfg *Config, m *manifest.Manifest) []validationIssue {
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return []validationIssue{{Message: "cannot determine the home directory: " + err.Error()}}
	}
	env := path.Env{Home: home.Native(), Lookup: os.LookupEnv}
	osName := string(cfg.platform().OS())
	repo, err := cfg.manifestPath(ctx)
	if err != nil {
		return []validationIssue{{Message: "cannot locate the repository: " + err.Error()}}
	}
	repoRoot := repo.Dir()

	var issues []validationIssue
	targets := map[string]string{}
	renderer := template.New(template.Options{})
	activeProfile := cfg.Profile
	if activeProfile == "" {
		activeProfile = m.DefaultProfile
	}
	if activeProfile == "" {
		activeProfile = "personal"
	}
	if cfg.Profile != "" {
		if _, ok := m.Profiles[cfg.Profile]; !ok && (len(m.Profiles) > 0 || cfg.Profile != "personal") {
			issues = append(issues, validationIssue{
				Field:   "profile",
				Message: fmt.Sprintf("--profile %q does not exist in [profiles]", cfg.Profile),
			})
		}
	}
	for i, d := range m.Dotfiles {
		id := manifest.EffectiveID(d)
		where := fmt.Sprintf("dotfiles[%d]", i)
		if !activeOn(d, osName, activeProfile) {
			continue
		}
		target := effectiveTarget(d, osName)
		if target != "" {
			abs, expErr := path.Expand(path.ExtPath(target), env)
			switch {
			case expErr != nil:
				issues = append(issues, validationIssue{
					Field:   where + ".target",
					Message: fmt.Sprintf("cannot resolve %q: %v (hint: use ~ or ${HOME}, and check the path is absolute)", target, expErr),
				})
			default:
				if prev, ok := targets[abs.Key()]; ok {
					msg := fmt.Sprintf("%q and %q both target %s", prev, id, abs)
					if prev == id {
						msg = fmt.Sprintf("duplicate target %s (id %q is declared more than once)", abs, id)
					}
					issues = append(issues, validationIssue{
						Field:   where + ".target",
						Message: msg,
					})
				} else {
					targets[abs.Key()] = id
				}
			}
		}
		if src := effectiveSource(d, osName); src != "" {
			srcPath := repoRoot.Join(path.RelPath(strings.ReplaceAll(src, `\`, "/")))
			info, statErr := cfg.fsys.Lstat(ctx, srcPath)
			switch {
			case statErr != nil && errors.Is(statErr, os.ErrNotExist):
				issues = append(issues, validationIssue{
					Field:   where + ".source",
					Message: fmt.Sprintf("source %s does not exist in the repository (hint: restore it from version control or add it with `dotctl add`)", src),
				})
			case statErr != nil:
				issues = append(issues, validationIssue{
					Field:   where + ".source",
					Message: fmt.Sprintf("cannot read source %s: %v", src, statErr),
				})
			case d.Kind == manifest.KindTree && info.Kind != fs.KindDir:
				issues = append(issues, validationIssue{
					Field:   where + ".source",
					Message: fmt.Sprintf("source %s must be a directory for kind = \"tree\"", src),
				})
			case d.Kind != manifest.KindTree && info.Kind == fs.KindDir:
				issues = append(issues, validationIssue{
					Field:   where + ".source",
					Message: fmt.Sprintf("source %s is a directory; set kind = \"tree\" to sync it", src),
				})
			}
		}
		if !templatedEntry(d) {
			continue
		}
		src := repoRoot.Join(path.RelPath(strings.ReplaceAll(d.Source, `\`, "/")))
		body, readErr := cfg.fsys.ReadFile(ctx, src)
		if readErr != nil {
			if !errors.Is(readErr, os.ErrNotExist) {
				issues = append(issues, validationIssue{
					Field: where + ".source", Message: fmt.Sprintf("cannot read template %s: %v", d.Source, readErr),
				})
			}
			continue
		}
		if err := renderer.ParseAll(ctx, map[string][]byte{id: body}); err != nil {
			issues = append(issues, validationIssue{
				Field: where + ".source", Message: "template syntax: " + err.Error(),
			})
		}
	}
	sort.SliceStable(issues, func(a, b int) bool {
		if issues[a].Line != issues[b].Line {
			return issues[a].Line < issues[b].Line
		}
		return issues[a].Field < issues[b].Field
	})
	return issues
}

// effectiveTarget returns the target in force on osName, honouring the OS
// overlay. An entry disabled on this OS still gets a syntactic check.
func effectiveTarget(d manifest.Dotfile, osName string) string {
	target := d.Target
	ov := d.Linux
	if osName == "windows" {
		ov = d.Windows
	}
	if ov != nil && ov.Target != "" {
		target = ov.Target
	}
	return target
}

// activeOn reports whether the entry participates in the given profile and OS.
// Inactive entries may legitimately share a target, so they are excluded from
// the duplicate-target check. The overlay can re-enable an entry, as in
// resolve.go.
func activeOn(d manifest.Dotfile, osName, profile string) bool {
	if len(d.Profiles) > 0 {
		found := false
		for _, p := range d.Profiles {
			if p == profile {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	ov := d.Linux
	if osName == "windows" {
		ov = d.Windows
	}
	enabled := d.Enabled
	if ov != nil && ov.Enabled != nil {
		enabled = ov.Enabled
	}
	if enabled != nil && !*enabled {
		return false
	}
	return true
}

// effectiveSource returns the source in force on osName, honouring the OS
// overlay.
func effectiveSource(d manifest.Dotfile, osName string) string {
	src := d.Source
	ov := d.Linux
	if osName == "windows" {
		ov = d.Windows
	}
	if ov != nil && ov.Source != "" {
		src = ov.Source
	}
	return src
}

// templatedEntry reports whether the source is rendered as a template.
func templatedEntry(d manifest.Dotfile) bool {
	if d.Encrypted || strings.HasSuffix(d.Source, ".age") {
		return false
	}
	if d.Templated || strings.HasSuffix(d.Source, ".tmpl") {
		return true
	}
	if d.Linux != nil && d.Linux.Templated != nil && *d.Linux.Templated {
		return true
	}
	if d.Windows != nil && d.Windows.Templated != nil && *d.Windows.Templated {
		return true
	}
	return false
}
