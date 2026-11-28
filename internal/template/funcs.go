package template

import (
	"encoding/json"
	"fmt"
	"strings"
	gotemplate "text/template"

	petoml "github.com/pelletier/go-toml/v2"

	"github.com/dotctl/dotctl/internal/path"
)

// funcsFor binds the function set to the current render's data. Closures keep
// helpers explicit instead of relying on globals.
func (e *Engine) funcsFor(data Data) gotemplate.FuncMap {
	return gotemplate.FuncMap{
		"os":        func() string { return data.OS },
		"arch":      func() string { return data.Arch },
		"hostname":  func() string { return data.Hostname },
		"user":      func() string { return data.User },
		"home":      func() string { return data.Home },
		"profile":   func() string { return data.Profile },
		"shell":     func() string { return data.Shell },
		"isWindows": func() bool { return data.OS == "windows" },
		"isLinux":   func() bool { return data.OS == "linux" },
		"isWSL":     func() bool { return data.IsWSL },

		"env": func(name string) string { return data.Env(name) },
		"envDefault": func(def, name string) string {
			if v := data.Env(name); v != "" {
				return v
			}
			return def
		},
		"secret": func(name string) (string, error) { return data.Secret(name) },

		"default": func(def, v any) any {
			switch vv := v.(type) {
			case nil:
				return def
			case string:
				if vv == "" {
					return def
				}
			}
			return v
		},
		"required": func(name string, v any) (any, error) {
			if v == nil || v == "" {
				return nil, fmt.Errorf("template: %s is required but empty", name)
			}
			return v, nil
		},
		"profileVar": func(name string) any {
			if v, ok := data.Vars[name]; ok {
				return v
			}
			return ""
		},
		"var": func(name string) any { return data.Vars[name] },

		"upper":     strings.ToUpper,
		"lower":     strings.ToLower,
		"trim":      strings.TrimSpace,
		"contains":  func(sub, s string) bool { return strings.Contains(s, sub) },
		"hasPrefix": func(prefix, s string) bool { return strings.HasPrefix(s, prefix) },
		"hasSuffix": func(suffix, s string) bool { return strings.HasSuffix(s, suffix) },
		"replace":   func(old, new, s string) string { return strings.ReplaceAll(s, old, new) },
		"join":      func(sep string, elems []string) string { return strings.Join(elems, sep) },
		"split":     func(sep, s string) []string { return strings.Split(s, sep) },
		"title":     titleCase,

		"quote": shellQuote,

		"toJson": func(v any) (string, error) {
			b, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
		"fromJson": func(s string) (any, error) {
			var v any
			if err := json.Unmarshal([]byte(s), &v); err != nil {
				return nil, err
			}
			return v, nil
		},
		"toToml": func(v any) (string, error) {
			b, err := petoml.Marshal(v)
			if err != nil {
				return "", err
			}
			return string(b), nil
		},

		"expandPath": func(s string) (string, error) {
			p, err := path.Expand(path.ExtPath(s), path.Env{Home: data.Home})
			if err != nil {
				return "", err
			}
			return p.String(), nil
		},

		"include": func(name string) (string, error) {
			if e.partials == nil {
				return "", fmt.Errorf("template: no partials configured")
			}
			s, ok := e.partials[name]
			if !ok {
				return "", fmt.Errorf("template: unknown partial %q", name)
			}
			return s, nil
		},

		"now":  func() string { return data.Clock().UTC().Format("2006-01-02T15:04:05Z07:00") },
		"fail": func(msg string) (string, error) { return "", fmt.Errorf("template: %s", msg) },
	}
}

func titleCase(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r == ' ' || r == '-' || r == '_' {
			up = true
			b.WriteRune(r)
			continue
		}
		if up {
			b.WriteString(strings.ToUpper(string(r)))
			up = false
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// shellQuote quotes s for POSIX shells using single quotes. Windows users
// should quote PowerShell strings explicitly.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
