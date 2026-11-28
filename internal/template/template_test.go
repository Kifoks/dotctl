package template_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dotctl/dotctl/internal/template"
)

func TestRenderOSConditionals(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{})
	src := []byte(`{{ if isWindows }}C:\x{{ else }}/x{{ end }}|{{ .OS }}|{{ .Profile }}`)
	out, err := eng.Render(ctx, "t", src, template.Data{OS: "linux", Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `/x|linux|work`; string(out) != want {
		t.Errorf("rendered = %q, want %q", out, want)
	}
	out, err = eng.Render(ctx, "t", src, template.Data{OS: "windows", Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), `C:\x|windows`) {
		t.Errorf("windows render = %q", out)
	}
}

func TestRenderVarsAndSecrets(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{})
	data := template.Data{
		OS:   "linux",
		Vars: map[string]any{"email": "me@example.com"},
		Secret: func(name string) (string, error) {
			return "token-" + name, nil
		},
		Clock: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	out, err := eng.Render(ctx, "t",
		[]byte(`email={{ .Vars.email }} token={{ secret "gh" }} now={{ now }}`), data)
	if err != nil {
		t.Fatal(err)
	}
	want := "email=me@example.com token=token-gh now=2026-01-02T03:04:05Z"
	if string(out) != want {
		t.Errorf("rendered = %q, want %q", out, want)
	}
}

func TestMissingKeyIsAnError(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{})
	_, err := eng.Render(ctx, "t", []byte(`{{ .Vars.nope }}`), template.Data{Vars: map[string]any{}})
	if err == nil {
		t.Fatal("expected an error for a missing map key")
	}
}

func TestParseErrorNamesTemplate(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{})
	_, err := eng.Render(ctx, "dotfiles.bad", []byte(`{{ if }}`), template.Data{})
	if err == nil || !strings.Contains(err.Error(), "dotfiles.bad") {
		t.Fatalf("error should name the template: %v", err)
	}
}

func TestParseAllDoesNotExecute(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{})
	err := eng.ParseAll(ctx, map[string][]byte{
		"a": []byte(`{{ .Vars.missing }}`),
	})
	if err != nil {
		t.Fatalf("ParseAll should not execute templates: %v", err)
	}
	if err := eng.ParseAll(ctx, map[string][]byte{"b": []byte(`{{ if }}`)}); err == nil {
		t.Fatal("ParseAll should reject syntax errors")
	}
}

func TestPartialInclude(t *testing.T) {
	ctx := context.Background()
	eng := template.New(template.Options{Partials: map[string]string{"greeting": "hello"}})
	out, err := eng.Render(ctx, "t", []byte(`{{ template "greeting" . }} {{ include "greeting" }}`), template.Data{})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "hello hello" {
		t.Errorf("rendered = %q", out)
	}
}
