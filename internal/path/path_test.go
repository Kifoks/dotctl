package path_test

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

func lookupEnv(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func TestExpandForms(t *testing.T) {
	home := "/home/me"
	if runtime.GOOS == "windows" {
		home = `C:\Users\me`
	}
	env := path.Env{Home: home, Lookup: lookupEnv(map[string]string{
		"HOME":        "/home/me",
		"USERPROFILE": `C:\Users\me`,
		"MYVAR":       "/opt/thing",
	})}

	tests := []struct {
		in   path.ExtPath
		want path.AbsPath
	}{
		{"~/.gitconfig", path.AbsPath("/home/me/.gitconfig")},
		{"${HOME}/.zshrc", path.AbsPath("/home/me/.zshrc")},
		{"${MYVAR}/bin", path.AbsPath("/opt/thing/bin")},
	}
	if runtime.GOOS == "windows" {
		tests = []struct {
			in   path.ExtPath
			want path.AbsPath
		}{
			{`C:\Users\me\.gitconfig`, "C:/Users/me/.gitconfig"},
			{`~/dotfiles`, "C:/Users/me/dotfiles"},
			{`%APPDATA%\Code\User`, "C:/Users/me/AppData/Roaming/Code/User"},
		}
		env.Lookup = lookupEnv(map[string]string{
			"APPDATA":     `C:\Users\me\AppData\Roaming`,
			"HOME":        `C:\Users\me`,
			"USERPROFILE": `C:\Users\me`,
		})
	}

	for _, tc := range tests {
		got, err := path.Expand(tc.in, env)
		if err != nil {
			t.Fatalf("Expand(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("Expand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExpandErrors(t *testing.T) {
	env := path.Env{Home: "/home/me", Lookup: lookupEnv(map[string]string{})}
	if runtime.GOOS == "windows" {
		env.Home = `C:\Users\me`
	}
	for _, in := range []path.ExtPath{"", "relative/path", "${MISSING_VAR}/x", "~nonexistent/x"} {
		if _, err := path.Expand(in, env); err == nil {
			t.Errorf("Expand(%q) succeeded, want error", in)
		}
	}
	if _, err := path.Expand("relative/path", env); !errors.Is(err, path.ErrNotAbsolute) {
		t.Errorf("expected ErrNotAbsolute, got %v", err)
	}
}

func TestExpandOSPlaceholders(t *testing.T) {
	homeRaw := "/home/me"
	if runtime.GOOS == "windows" {
		homeRaw = `C:\Users\me`
	}
	home := path.AbsPath(strings.ReplaceAll(homeRaw, `\`, "/"))
	appData := home.Join(".config")
	if runtime.GOOS == "windows" {
		appData = home.Join("AppData/Roaming")
	}

	// The lookup below is empty on purpose: a manifest written on the other OS
	// must still resolve through the platform aliases.
	env := path.Env{Home: homeRaw, Lookup: lookupEnv(map[string]string{})}
	tests := []struct {
		in   path.ExtPath
		want path.AbsPath
	}{
		{"${HOME}/dotfiles", home.Join("dotfiles")},
		{"${USERPROFILE}/dotfiles", home.Join("dotfiles")},
		{"${APPDATA}/dotctl/age.key", appData.Join("dotctl/age.key")},
	}
	for _, tc := range tests {
		got, err := path.Expand(tc.in, env)
		if err != nil {
			t.Fatalf("Expand(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("Expand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// A real value always wins over the alias.
	other := home.Join("other")
	env.Lookup = lookupEnv(map[string]string{"HOME": other.String()})
	got, err := path.Expand("${HOME}/dotfiles", env)
	if err != nil {
		t.Fatalf("Expand with real HOME: %v", err)
	}
	if want := other.Join("dotfiles"); got != want {
		t.Errorf("Expand(${HOME}) = %q, want %q", got, want)
	}
}

func TestCleanAndJoin(t *testing.T) {
	base := path.AbsPath("/home/me")
	got := base.Join("a/../b/./c")
	if want := path.AbsPath("/home/me/b/c"); got != want {
		t.Errorf("Join = %q, want %q", got, want)
	}
	if got := path.AbsPath("/a").Join("../../x"); got != "/x" {
		t.Errorf("clean escape = %q", got)
	}
}

func TestRootJoin(t *testing.T) {
	root := path.AbsPath("/")
	if got, want := root.Join("repo"), path.AbsPath("/repo"); got != want {
		t.Errorf("root.Join(repo) = %q, want %q", got, want)
	}
	if got, want := root.Join("a/b"), path.AbsPath("/a/b"); got != want {
		t.Errorf("root.Join(a/b) = %q, want %q", got, want)
	}
}

func TestDirBaseExt(t *testing.T) {
	p := path.AbsPath("/home/me/.config/nvim/init.lua")
	if got, want := p.Dir(), path.AbsPath("/home/me/.config/nvim"); got != want {
		t.Errorf("Dir = %q, want %q", got, want)
	}
	if got, want := p.Base(), "init.lua"; got != want {
		t.Errorf("Base = %q, want %q", got, want)
	}
	if got, want := p.Ext(), ".lua"; got != want {
		t.Errorf("Ext = %q, want %q", got, want)
	}
}

func TestRelTo(t *testing.T) {
	a := path.AbsPath("/home/me/.config/nvim/init.lua")
	b := path.AbsPath("/home/me")
	rel, err := a.RelTo(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := path.RelPath(".config/nvim/init.lua"); rel != want {
		t.Errorf("RelTo = %q, want %q", rel, want)
	}
	if !rel.Valid() {
		t.Errorf("%q should be a valid relative path", rel)
	}
	if got, err := b.RelTo(b); err != nil || got != "." {
		t.Errorf("RelTo self = %q, %v", got, err)
	}
}

func TestRelPathValid(t *testing.T) {
	for _, ok := range []path.RelPath{"a", "a/b", "a/b/c"} {
		if !ok.Valid() {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []path.RelPath{"", ".", "/abs", "../escape", "a/../../b"} {
		if bad.Valid() {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestKeyCaseFolding(t *testing.T) {
	a := path.AbsPath("/Home/Me/File")
	b := path.AbsPath("/home/me/file")
	same := a.Key() == b.Key()
	if runtime.GOOS == "windows" && !same {
		t.Errorf("windows keys should fold case")
	}
	if runtime.GOOS == "linux" && same {
		t.Errorf("linux keys should be case-sensitive")
	}
}

func TestMain(m *testing.M) { os.Exit(m.Run()) }
