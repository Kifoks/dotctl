package manifest_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

func testHome() (path.AbsPath, func(string) (string, bool)) {
	if runtime.GOOS == "windows" {
		home := path.AbsPath("C:/Users/me")
		return home, func(name string) (string, bool) {
			switch name {
			case "USERPROFILE":
				return `C:\Users\me`, true
			case "APPDATA":
				return `C:\Users\me\AppData\Roaming`, true
			}
			return "", false
		}
	}
	home := path.AbsPath("/home/me")
	return home, func(name string) (string, bool) {
		if name == "HOME" {
			return "/home/me", true
		}
		return "", false
	}
}

func sampleManifest() string {
	target := "${HOME}/.gitconfig"
	linuxTarget := "${HOME}/.bashrc"
	if runtime.GOOS == "windows" {
		target = "${USERPROFILE}/.gitconfig"
		linuxTarget = "/home/me/.bashrc"
	}
	return `
schema = 1
name = "test"
default_profile = "personal"

[settings]
backup_keep = 3
link_strategy = "copy"

[secrets]
identity_file = "~/.config/dotctl/age.key"
recipients = ["age1qk5zyg4v0w4m2m9a3l8t7r6v5n4c3x2z1y0abcd"]
vault = "secrets/vault.age"

[[secrets.refs]]
name = "github_token"
key = "github_token"

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig.tmpl"
target = "` + target + `"
templated = true
mode = "0644"
tags = ["git"]

  [dotfiles.windows]
  target = "` + target + `"

[[dotfiles]]
id = "bashrc"
source = "shell/bashrc"
target = "` + linuxTarget + `"
tags = ["shell"]
  [dotfiles.linux]
  target = "` + linuxTarget + `"
  [dotfiles.windows]
  enabled = false

[packages.apt]
packages = ["git", "ripgrep"]

[[packages.apt.specs]]
name = "docker.io"
profiles = ["work"]

[packages.npm]
packages = ["typescript"]

[profiles.personal]
variables = { email = "me@example.com", editor = "nvim" }

[profiles.work]
extends = "personal"
variables = { email = "me@corp.example" }
  [profiles.work.packages]
  apt = ["kubectl"]
  [profiles.work.dotfiles]
  exclude = ["bashrc"]
`
}

func TestParseAndValidate(t *testing.T) {
	m, err := manifest.Parse([]byte(sampleManifest()))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Schema != 1 || m.Name != "test" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if len(m.Dotfiles) != 2 {
		t.Fatalf("dotfiles = %d, want 2", len(m.Dotfiles))
	}
}

func TestParseAcceptsBOM(t *testing.T) {
	src := append([]byte{0xEF, 0xBB, 0xBF}, []byte("schema = 1\n")...)
	if _, err := manifest.Parse(src); err != nil {
		t.Fatalf("BOM-prefixed manifest rejected: %v", err)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := manifest.Parse([]byte("schema = 1\nnonsense = true\n"))
	if err == nil {
		t.Fatal("expected an error for unknown field")
	}
	if !strings.Contains(err.Error(), "nonsense") {
		t.Errorf("error should name the bad field: %v", err)
	}
}

func TestParseRejectsNewerSchema(t *testing.T) {
	if _, err := manifest.Parse([]byte("schema = 2\n")); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	m, err := manifest.Parse([]byte(sampleManifest()))
	if err != nil {
		t.Fatal(err)
	}
	data, err := manifest.Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	m2, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("re-parse: %v\n%s", err, data)
	}
	data2, err := manifest.Encode(m2)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(data2) {
		t.Errorf("encoding is not stable:\n--- first ---\n%s\n--- second ---\n%s", data, data2)
	}
	if len(m2.Dotfiles) != len(m.Dotfiles) {
		t.Errorf("dotfiles lost in round trip: %d vs %d", len(m2.Dotfiles), len(m.Dotfiles))
	}
}

func TestResolveProfilesAndOverlays(t *testing.T) {
	home, lookup := testHome()
	m, err := manifest.Parse([]byte(sampleManifest()))
	if err != nil {
		t.Fatal(err)
	}
	osName := "linux"
	if runtime.GOOS == "windows" {
		osName = "windows"
	}

	r, err := manifest.Resolve(m, manifest.ResolveOptions{
		Profile: "personal", OS: osName, Home: home, Lookup: lookup,
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	wantEntries := 2
	if osName == "windows" {
		wantEntries = 1 // bashrc is disabled via [dotfiles.windows]
	}
	if len(r.Entries) != wantEntries {
		t.Fatalf("entries = %d, want %d", len(r.Entries), wantEntries)
	}
	if len(r.Packages["apt"].Packages) != 2 {
		t.Errorf("apt packages = %v", r.Packages["apt"].Packages)
	}
	if v, ok := r.Vars["email"].(string); !ok || v != "me@example.com" {
		t.Errorf("vars.email = %v", r.Vars["email"])
	}

	work, err := manifest.Resolve(m, manifest.ResolveOptions{
		Profile: "work", OS: osName, Home: home, Lookup: lookup,
	})
	if err != nil {
		t.Fatalf("Resolve(work): %v", err)
	}
	if v := work.Vars["email"]; v != "me@corp.example" {
		t.Errorf("work email = %v", v)
	}
	if len(work.Entries) != 1 || work.Entries[0].ID != "gitconfig" {
		t.Errorf("work entries = %+v", work.Entries)
	}
	var apt []string
	apt = append(apt, work.Packages["apt"].Packages...)
	for _, s := range work.Packages["apt"].Specs {
		apt = append(apt, s.Name)
	}
	if !contains(apt, "kubectl") {
		t.Errorf("work should add kubectl: %v", apt)
	}
	if !contains(apt, "docker.io") {
		t.Errorf("work should keep profile-scoped specs: %v", apt)
	}
}

func TestResolveWindowsOverlayDisablesEntry(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows overlay")
	}
	home, lookup := testHome()
	m, err := manifest.Parse([]byte(sampleManifest()))
	if err != nil {
		t.Fatal(err)
	}
	r, err := manifest.Resolve(m, manifest.ResolveOptions{Profile: "personal", OS: "windows", Home: home, Lookup: lookup})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range r.Entries {
		if e.ID == "bashrc" {
			t.Fatalf("bashrc should be disabled on windows")
		}
	}
}

func TestResolveDuplicateTarget(t *testing.T) {
	home, lookup := testHome()
	src := `
schema = 1
[[dotfiles]]
id = "a"
source = "a"
target = "${HOME}/same"
[[dotfiles]]
id = "b"
source = "b"
target = "${HOME}/same"
`
	if runtime.GOOS == "windows" {
		src = strings.ReplaceAll(src, "${HOME}", "${USERPROFILE}")
	}
	m, err := manifest.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	_, err = manifest.Resolve(m, manifest.ResolveOptions{OS: "linux", Home: home, Lookup: lookup})
	if runtime.GOOS == "windows" {
		_, err = manifest.Resolve(m, manifest.ResolveOptions{OS: "windows", Home: home, Lookup: lookup})
	}
	if err == nil || !strings.Contains(err.Error(), "both target") {
		t.Fatalf("expected duplicate target error, got %v", err)
	}
}

func TestValidateCatchesBadFields(t *testing.T) {
	src := `
schema = 1
[[dotfiles]]
source = "a"
target = "/tmp/a"
link = "teleport"
mode = "0999"
`
	if _, err := manifest.Parse([]byte(src)); err == nil {
		t.Fatal("expected validation errors")
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
