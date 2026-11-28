package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// DetectManagers probes every known package manager.
func DetectManagers(ctx context.Context, reg pkgmgr.Registry) []pkgmgr.AvailabilityReport {
	reports := make([]pkgmgr.AvailabilityReport, 0, len(pkgmgr.KnownManagers()))
	for _, name := range pkgmgr.KnownManagers() {
		m, ok := reg.Get(name)
		if !ok {
			continue
		}
		reports = append(reports, m.Probe(ctx))
	}
	return reports
}

// Merge folds scan results into an existing manifest without deleting entries
// or overwriting user choices.
func Merge(old *manifest.Manifest, res Result, osName platform.OS, home path.AbsPath) *manifest.Manifest {
	var m *manifest.Manifest
	if old != nil {
		m = clone(old)
	} else {
		m = &manifest.Manifest{Schema: manifest.SchemaVersion, DefaultProfile: "personal"}
	}
	if m.Schema == 0 {
		m.Schema = manifest.SchemaVersion
	}
	if m.DefaultProfile == "" {
		m.DefaultProfile = "personal"
	}
	if m.Scan == nil {
		m.Scan = &manifest.ScanConfig{
			Include:  []string{"git", "shell", "editor", "ssh", "terminal"},
			MaxDepth: 3,
		}
	}

	byID := make(map[string]int, len(m.Dotfiles))
	for i, d := range m.Dotfiles {
		byID[manifest.EffectiveID(d)] = i
	}

	cands := append([]Candidate(nil), res.Candidates...)
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })

	for _, c := range cands {
		if !c.Managed {
			continue
		}
		target := portableTarget(c.Target, home, osName)
		if idx, ok := byID[c.ID]; ok {
			// Existing entries keep their source (it may be templated or
			// encrypted) and every other user choice; only the target is
			// refreshed when the machine layout moved.
			if d := &m.Dotfiles[idx]; d.Target != target {
				d.Target = target
			}
			continue
		}
		d := manifest.Dotfile{
			ID:        c.ID,
			Source:    string(c.Source),
			Target:    target,
			Kind:      c.Kind,
			Encrypted: c.Encrypted,
			Tags:      []string{c.Detector},
		}
		if c.Kind == manifest.KindFile {
			d.Mode = "0644"
		}
		m.Dotfiles = append(m.Dotfiles, d)
		byID[c.ID] = len(m.Dotfiles) - 1
	}

	if m.Packages == nil {
		m.Packages = map[string]manifest.PackageGroup{}
	}
	return m
}

// Review summarises what Merge changed.
func Review(old, merged *manifest.Manifest) string {
	var b strings.Builder
	oldIDs := map[string]bool{}
	if old != nil {
		for _, d := range old.Dotfiles {
			oldIDs[manifest.EffectiveID(d)] = true
		}
	}
	added := 0
	for _, d := range merged.Dotfiles {
		if !oldIDs[manifest.EffectiveID(d)] {
			added++
			fmt.Fprintf(&b, "+ %s -> %s\n", d.Source, d.Target)
		}
	}
	fmt.Fprintf(&b, "\n%d entries (%d new)\n", len(merged.Dotfiles), added)
	return b.String()
}

// clone deep-copies a manifest so a dry scan never mutates the caller's value.
func clone(m *manifest.Manifest) *manifest.Manifest {
	data, err := json.Marshal(m)
	if err != nil {
		return m
	}
	var out manifest.Manifest
	if err := json.Unmarshal(data, &out); err != nil {
		return m
	}
	return &out
}

// portableTarget rewrites a home-relative path into a portable variable form.
func portableTarget(target, home path.AbsPath, osName platform.OS) string {
	rel, err := target.RelTo(home)
	if err != nil {
		return target.String()
	}
	prefix := "${HOME}"
	if osName == platform.Windows {
		prefix = "${USERPROFILE}"
	}
	if string(rel) == "." {
		return prefix
	}
	if !rel.Valid() {
		return target.String()
	}
	return prefix + "/" + string(rel)
}
