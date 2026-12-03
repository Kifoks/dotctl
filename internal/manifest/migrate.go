package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	petoml "github.com/pelletier/go-toml/v2"
)

// MigrationReport describes what Migrate changed.
type MigrationReport struct {
	// From and To are schema versions.
	From int
	To   int
	// Changed reports whether a rewrite is needed.
	Changed bool
	// Notes lists individual field migrations, in stable order.
	Notes []string
}

// Migrate upgrades manifest bytes to SchemaVersion.
//
// A missing schema is treated as the legacy schema 0 and receives
// `schema = 1`. In schema 0 the deprecated `profiles.<name>.vars` map is
// merged into `variables`, with existing `variables` winning on conflict.
//
// The result is canonical TOML, verified by a strict Parse before it is
// returned. Unknown fields still fail: migration moves known legacy shapes, it
// does not guess at arbitrary ones.
func Migrate(data []byte) ([]byte, MigrationReport, error) {
	var report MigrationReport
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var root map[string]any
	dec := petoml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&root); err != nil {
		var de *petoml.DecodeError
		if errors.As(err, &de) {
			return nil, report, fmt.Errorf("manifest: %s", de.String())
		}
		return nil, report, fmt.Errorf("manifest: %w", err)
	}
	if root == nil {
		return nil, report, fmt.Errorf("manifest: empty document")
	}

	from, err := schemaOf(root)
	if err != nil {
		return nil, report, err
	}
	report.From, report.To = from, SchemaVersion
	if from > SchemaVersion {
		return nil, report, fmt.Errorf("manifest: schema %d is newer than this dotctl supports (%d); upgrade dotctl", from, SchemaVersion)
	}
	if from == SchemaVersion {
		return data, report, nil
	}

	for v := from; v < SchemaVersion; v++ {
		switch v {
		case 0:
			notes := migrateV0toV1(root)
			report.Notes = append(report.Notes, notes...)
		default:
			return nil, report, fmt.Errorf("manifest: no migration from schema %d", v)
		}
	}
	root["schema"] = int64(SchemaVersion)

	raw, err := petoml.Marshal(root)
	if err != nil {
		return nil, report, fmt.Errorf("manifest: encode migrated document: %w", err)
	}
	m, err := Parse(raw)
	if err != nil {
		return nil, report, fmt.Errorf("migrated manifest does not validate: %w", err)
	}
	out, err := Encode(m)
	if err != nil {
		return nil, report, err
	}
	report.Changed = true
	sort.Strings(report.Notes)
	return out, report, nil
}

// schemaOf reads the schema field, treating a missing value as 0.
func schemaOf(root map[string]any) (int, error) {
	raw, ok := root["schema"]
	if !ok {
		return 0, nil
	}
	switch n := raw.(type) {
	case int64:
		if n < 0 || n > 1<<20 {
			return 0, fmt.Errorf("manifest: invalid schema %d", n)
		}
		return int(n), nil
	default:
		return 0, fmt.Errorf("manifest: schema must be an integer, got %T", raw)
	}
}

// migrateV0toV1 folds the deprecated profiles.*.vars map into variables.
func migrateV0toV1(root map[string]any) []string {
	var notes []string
	profiles, _ := root["profiles"].(map[string]any)
	for name, raw := range profiles {
		profile, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		varsRaw, ok := profile["vars"]
		if !ok {
			continue
		}
		vars, ok := varsRaw.(map[string]any)
		if !ok {
			// Leave a malformed value for validation to reject with a line-
			// aware error rather than dropping it silently.
			continue
		}
		if existing, ok := profile["variables"].(map[string]any); ok {
			for k, v := range vars {
				if _, taken := existing[k]; !taken {
					existing[k] = v
				}
			}
		} else {
			profile["variables"] = vars
		}
		delete(profile, "vars")
		notes = append(notes, "profiles."+name+".vars -> variables")
	}
	return notes
}

// Describe renders a one-line human summary of the migration.
func (r MigrationReport) Describe() string {
	if !r.Changed {
		return fmt.Sprintf("already at schema %d", r.To)
	}
	s := fmt.Sprintf("schema %d -> %d", r.From, r.To)
	if len(r.Notes) > 0 {
		s += ": " + strings.Join(r.Notes, "; ")
	}
	return s
}
