package path

import (
	"fmt"
	"runtime"
	"strings"
)

// Env supplies the inputs for expansion. It is a value, not a global, so tests
// and dry runs are deterministic.
type Env struct {
	// Home is the user's home directory in internal or native form.
	Home string
	// Lookup resolves environment variables. A missing or empty value must
	// report false.
	Lookup func(name string) (string, bool)
}

// Expand expands an external path into an internal absolute path.
//
// Supported forms:
//
//	~                     home
//	~/x  ~\x              home + /x
//	${NAME}               environment variable (any OS)
//	%NAME%                environment variable (Windows only)
//	C:\x  C:/x  \\s\sh    Windows absolute forms
//	/x                    POSIX absolute
//
// Anything that does not expand to an absolute path is an error; dotctl never
// writes to a path whose location depends on the current working directory.
func Expand(ex ExtPath, env Env) (AbsPath, error) {
	raw := strings.TrimSpace(string(ex))
	if raw == "" {
		return "", ErrEmpty
	}
	if runtime.GOOS == "windows" {
		raw = strings.ReplaceAll(raw, `\`, "/")
	}

	home := strings.TrimSpace(env.Home)
	if home != "" && runtime.GOOS == "windows" {
		home = strings.ReplaceAll(home, `\`, "/")
	}
	if home != "" && isAbs(home) {
		home = cleanAbs(home)
	}

	switch {
	case raw == "~":
		if home == "" || !isAbs(home) {
			return "", fmt.Errorf("path: cannot expand %q: home directory unknown", raw)
		}
		return AbsPath(home), nil
	case strings.HasPrefix(raw, "~/"):
		if home == "" || !isAbs(home) {
			return "", fmt.Errorf("path: cannot expand %q: home directory unknown", raw)
		}
		return AbsPath(cleanAbs(home + raw[1:])), nil
	case strings.HasPrefix(raw, "~"):
		return "", fmt.Errorf("path: unsupported home expansion in %q (use ~/…)", raw)
	}

	expanded, err := expandVars(raw, expandLookup(env))
	if err != nil {
		return "", err
	}
	expanded = strings.TrimSpace(expanded)
	if expanded == "" {
		return "", fmt.Errorf("path: %q expanded to an empty string", raw)
	}
	if runtime.GOOS == "windows" {
		expanded = strings.ReplaceAll(expanded, `\`, "/")
	}
	if !isAbs(expanded) {
		if strings.HasPrefix(expanded, "~") {
			return "", fmt.Errorf("path: cannot expand %q: home directory unknown", raw)
		}
		return "", fmt.Errorf("%w: %q (use an absolute path, ~/…, or ${VAR})", ErrNotAbsolute, expanded)
	}
	return AbsPath(cleanAbs(expanded)), nil
}

// expandLookup wraps lookup with cross-platform aliases, so a manifest written
// on one OS still resolves on the other. Windows and POSIX name the home
// directory differently (USERPROFILE vs HOME), and APPDATA names the same
// pre-user configuration root that POSIX calls ~/.config.
func expandLookup(env Env) func(string) (string, bool) {
	lookup := env.Lookup
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	home := strings.TrimSpace(env.Home)
	return func(name string) (string, bool) {
		if v, ok := lookup(name); ok && v != "" {
			return v, true
		}
		if home == "" {
			return "", false
		}
		switch name {
		case "HOME", "USERPROFILE":
			return home, true
		case "APPDATA":
			if runtime.GOOS == "windows" {
				return home + "/AppData/Roaming", true
			}
			return home + "/.config", true
		}
		return "", false
	}
}

// expandVars replaces ${NAME} everywhere and %NAME% on Windows. Unknown
// variables are errors so a typo cannot silently produce a wrong path.
func expandVars(s string, lookup func(string) (string, bool)) (string, error) {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "${") {
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return "", fmt.Errorf("path: unterminated ${ in %q", s)
			}
			name := s[i+2 : i+2+end]
			if name == "" {
				return "", fmt.Errorf("path: empty variable name in %q", s)
			}
			v, ok := lookup(name)
			if !ok || v == "" {
				return "", fmt.Errorf("path: environment variable %s is not set (needed by %q)", name, s)
			}
			b.WriteString(v)
			i += 2 + end + 1
			continue
		}
		if runtime.GOOS == "windows" && s[i] == '%' {
			end := strings.IndexByte(s[i+1:], '%')
			if end > 0 {
				name := s[i+1 : i+1+end]
				v, ok := lookup(name)
				if !ok || v == "" {
					return "", fmt.Errorf("path: environment variable %%%s%% is not set (needed by %q)", name, s)
				}
				b.WriteString(v)
				i += 1 + end + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String(), nil
}
