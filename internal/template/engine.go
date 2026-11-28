// Package template implements dotctl's deliberately small template engine.
//
// It is text/template with a curated function set: no Sprig, no randomness, no
// wall clock unless injected. That keeps rendered output deterministic and
// makes `dotctl diff` trustworthy.
package template

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	gotemplate "text/template"
	"time"
)

// Data is the template context.
type Data struct {
	OS       string // "linux" | "windows"
	Arch     string // "amd64" | "arm64"
	Hostname string
	User     string
	Home     string
	Profile  string
	Shell    string
	IsWSL    bool
	// Vars are profile variables plus --var overrides.
	Vars map[string]any
	// Env resolves an environment variable ("" when unset).
	Env func(string) string
	// Secret resolves a secret from the vault.
	Secret func(string) (string, error)
	// Clock is injectable for tests.
	Clock func() time.Time
}

// Renderer renders templates.
type Renderer interface {
	// Render executes one template.
	Render(ctx context.Context, id string, src []byte, data Data) ([]byte, error)
	// ParseAll validates every source without executing it.
	ParseAll(ctx context.Context, sources map[string][]byte) error
}

// Engine is the default Renderer.
type Engine struct {
	partials map[string]string
	extra    gotemplate.FuncMap
}

// Options configures an Engine.
type Options struct {
	// Partials are named templates usable via {{ template "name" . }} and
	// {{ include "name" }}.
	Partials map[string]string
	// ExtraFuncs are additional functions (tests, embedders).
	ExtraFuncs gotemplate.FuncMap
}

// New builds an Engine.
func New(opts Options) *Engine {
	return &Engine{partials: opts.Partials, extra: opts.ExtraFuncs}
}

var _ Renderer = (*Engine)(nil)

// Render executes a template with the given data.
func (e *Engine) Render(ctx context.Context, id string, src []byte, data Data) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tmpl, err := e.parse(ctx, id, src, data)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("template %s: %w", id, err)
	}
	return buf.Bytes(), nil
}

// ParseAll validates every template without executing it.
func (e *Engine) ParseAll(ctx context.Context, sources map[string][]byte) error {
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, id := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := e.parse(ctx, id, sources[id], Data{}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) parse(ctx context.Context, id string, src []byte, data Data) (*gotemplate.Template, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if data.Vars == nil {
		data.Vars = map[string]any{}
	}
	if data.Env == nil {
		data.Env = func(string) string { return "" }
	}
	if data.Secret == nil {
		data.Secret = func(name string) (string, error) {
			return "", fmt.Errorf("template %s: secret %q requested but no vault is configured", id, name)
		}
	}
	if data.Clock == nil {
		data.Clock = time.Now
	}
	tmpl := gotemplate.New(id).Option("missingkey=error").Funcs(e.funcsFor(data))
	if e.extra != nil {
		tmpl = tmpl.Funcs(e.extra)
	}
	// Partials are registered before the main body so definitions can be
	// referenced in either order.
	names := make([]string, 0, len(e.partials))
	for name := range e.partials {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := tmpl.New(name).Parse(e.partials[name]); err != nil {
			return nil, fmt.Errorf("template %s: partial %q: %w", id, name, err)
		}
	}
	if _, err := tmpl.Parse(string(src)); err != nil {
		return nil, fmt.Errorf("template %s: %w", id, err)
	}
	return tmpl, nil
}
