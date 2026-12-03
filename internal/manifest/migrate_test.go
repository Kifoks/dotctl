package manifest

import (
	"strings"
	"testing"
)

func TestMigrateAddsSchemaAndMovesVars(t *testing.T) {
	const legacy = `
[profiles.personal.vars]
editor = "vim"
pager = "less"

[profiles.personal.variables]
editor = "nvim"
shell = "zsh"
`
	out, report, err := Migrate([]byte(legacy))
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if !report.Changed || report.From != 0 || report.To != SchemaVersion {
		t.Fatalf("report = %+v, want 0 -> %d changed", report, SchemaVersion)
	}
	if len(report.Notes) != 1 || !strings.Contains(report.Notes[0], "vars -> variables") {
		t.Fatalf("notes = %v, want the vars rename", report.Notes)
	}
	m, err := Parse(out)
	if err != nil {
		t.Fatalf("migrated manifest does not parse: %v\n%s", err, out)
	}
	p := m.Profiles["personal"]
	if got := p.Variables["editor"]; got != "nvim" {
		t.Errorf("editor = %v, want the existing variables value nvim", got)
	}
	if got := p.Variables["pager"]; got != "less" {
		t.Errorf("pager = %v, want merged less", got)
	}
	if got := p.Variables["shell"]; got != "zsh" {
		t.Errorf("shell = %v, want zsh", got)
	}
	if len(p.Vars) != 0 {
		t.Errorf("deprecated vars map survived: %v", p.Vars)
	}
	if m.Schema != SchemaVersion {
		t.Errorf("schema = %d, want %d", m.Schema, SchemaVersion)
	}
}

func TestMigrateCurrentSchemaIsNoop(t *testing.T) {
	const current = "schema = 1\n\n[[dotfiles]]\nsource = \"a\"\ntarget = \"${HOME}/a\"\n"
	out, report, err := Migrate([]byte(current))
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if report.Changed {
		t.Fatalf("report = %+v, want unchanged", report)
	}
	if string(out) != current {
		t.Fatalf("Migrate rewrote a current manifest:\n%s", out)
	}
}

func TestMigrateRejectsNewerSchema(t *testing.T) {
	_, _, err := Migrate([]byte("schema = 2\n"))
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want a newer-schema error", err)
	}
}

func TestMigrateRejectsUnknownFieldsAfterMigration(t *testing.T) {
	_, _, err := Migrate([]byte("not_a_manifest = true\n"))
	if err == nil || !strings.Contains(err.Error(), "not_a_manifest") {
		t.Fatalf("err = %v, want the unknown field to fail validation", err)
	}
}
