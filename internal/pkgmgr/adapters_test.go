package pkgmgr_test

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/pkgmgr/apt"
	"github.com/dotctl/dotctl/internal/pkgmgr/cargo"
	"github.com/dotctl/dotctl/internal/pkgmgr/registry"
	"github.com/dotctl/dotctl/internal/pkgmgr/winget"
	"github.com/dotctl/dotctl/internal/platform"
)

type result struct {
	stdout string
	stderr string
	err    error
}

type call struct {
	name string
	args []string
}

type fakeExec struct {
	paths     map[string]string
	responses map[string]result
	calls     []call
}

func newFake() *fakeExec {
	return &fakeExec{paths: map[string]string{}, responses: map[string]result{}}
}

func key(name string, args []string) string { return name + " " + strings.Join(args, " ") }

func (f *fakeExec) Run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, call{name: name, args: args})
	if r, ok := f.responses[key(name, args)]; ok {
		return []byte(r.stdout), []byte(r.stderr), r.err
	}
	return nil, []byte("simulated failure"), errors.New("exit status 1")
}

func (f *fakeExec) LookPath(name string) (string, error) {
	if p, ok := f.paths[name]; ok {
		return p, nil
	}
	return "", errors.New("not found in PATH")
}

func (f *fakeExec) callNames() []string {
	out := make([]string, 0, len(f.calls))
	for _, c := range f.calls {
		out = append(out, key(c.name, c.args))
	}
	return out
}

func hasCall(f *fakeExec, want string) bool {
	for _, c := range f.callNames() {
		if c == want {
			return true
		}
	}
	return false
}

func TestWingetMissingCLI(t *testing.T) {
	fe := newFake()
	rep := winget.New(fe).Probe(context.Background())
	if rep.State != pkgmgr.CLIMissing {
		t.Fatalf("state = %v, want CLIMissing", rep.State)
	}
	if rep.Remediation == "" {
		t.Error("missing CLI should carry a remediation hint")
	}
}

func TestWingetDryRunRunsNothing(t *testing.T) {
	fe := newFake()
	fe.paths["winget"] = "winget.exe"
	fe.responses["winget --version"] = result{stdout: "v1.9.1000\n"}
	m := winget.New(fe)
	if rep := m.Probe(context.Background()); rep.State != pkgmgr.Available {
		t.Fatalf("probe = %v", rep.State)
	}
	results, err := m.Install(context.Background(),
		[]pkgmgr.Spec{{Name: "Git.Git"}, {Name: "Foo.Bar"}},
		pkgmgr.InstallOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Status != pkgmgr.Planned {
		t.Fatalf("results = %+v", results)
	}
	if len(fe.calls) != 1 { // only the --version probe
		t.Fatalf("dry run executed commands: %v", fe.callNames())
	}
}

func TestWingetInstallIdempotentAndArgvOnly(t *testing.T) {
	fe := newFake()
	fe.paths["winget"] = "winget.exe"
	fe.responses["winget --version"] = result{stdout: "v1.9.1000\n"}
	fe.responses["winget list --id Git.Git --exact --accept-source-agreements --disable-interactivity"] =
		result{stdout: "Name  Id  Version\nGit.Git  Git.Git  2.44.0\n"}
	fe.responses["winget list --id Foo.Bar --exact --accept-source-agreements --disable-interactivity"] =
		result{stdout: "No installed package found matching input criteria.\n"}
	fe.responses["winget install --id Foo.Bar --exact --silent --accept-package-agreements --accept-source-agreements --source winget"] =
		result{stdout: "Successfully installed\n"}

	m := winget.New(fe)
	results, err := m.Install(context.Background(),
		[]pkgmgr.Spec{{Name: "Git.Git"}, {Name: "Foo.Bar"}},
		pkgmgr.InstallOptions{Elevated: true})
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]pkgmgr.ResultStatus{}
	for _, r := range results {
		statuses[r.Spec.Name] = r.Status
	}
	if statuses["Git.Git"] != pkgmgr.AlreadyPresent {
		t.Errorf("Git.Git = %v, want already-present", statuses["Git.Git"])
	}
	if statuses["Foo.Bar"] != pkgmgr.Installed {
		t.Errorf("Foo.Bar = %v, want installed", statuses["Foo.Bar"])
	}
	if hasCall(fe, "winget install --id Git.Git --exact --silent --accept-package-agreements --accept-source-agreements --source winget") {
		t.Error("already-present package was installed again")
	}
	// The install must be an argv list: the package id is a separate argument.
	for _, c := range fe.calls {
		if c.name == "winget" && len(c.args) > 0 && c.args[0] == "install" {
			for _, a := range c.args {
				if strings.ContainsAny(a, "|&;") {
					t.Errorf("suspicious shell metacharacter in argv: %q", a)
				}
			}
		}
	}
}

func TestAptUsesSudoNonInteractive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("apt is Linux-only; behaviour is covered by the argv assertions on Linux CI")
	}
	fe := newFake()
	fe.paths["apt-get"] = "/usr/bin/apt-get"
	fe.responses["apt-get --version"] = result{stdout: "apt 2.7.14 (amd64)\n"}
	fe.responses["dpkg-query -W -f=${Package} ${Version}\n"] = result{stdout: "git 1:2.43.0-1\n"}
	fe.responses["sudo -n apt-get install -y --no-install-recommends ripgrep"] = result{stdout: "ok\n"}

	m := apt.New(fe)
	results, err := m.Install(context.Background(),
		[]pkgmgr.Spec{{Name: "git"}, {Name: "ripgrep"}},
		pkgmgr.InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Status != pkgmgr.AlreadyPresent {
		t.Errorf("git = %v, want already-present", results[0].Status)
	}
	if results[1].Status != pkgmgr.Installed {
		t.Errorf("ripgrep = %v, want installed", results[1].Status)
	}
	if !hasCall(fe, "sudo -n apt-get install -y --no-install-recommends ripgrep") {
		t.Errorf("expected a sudo -n apt-get invocation, got %v", fe.callNames())
	}
}

func TestCargoListParsing(t *testing.T) {
	fe := newFake()
	fe.paths["cargo"] = "/usr/bin/cargo"
	fe.responses["cargo --version"] = result{stdout: "cargo 1.80.0\n"}
	fe.responses["cargo install --list"] = result{stdout: "bat v0.24.0:\n    bat\nfd-find v10.2.0:\n    fd\n"}
	m := cargo.New(fe)
	pkgs, err := m.Installed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("packages = %+v", pkgs)
	}
	if pkgs[0].Name != "bat" || pkgs[0].Version != "v0.24.0" {
		t.Errorf("first package = %+v", pkgs[0])
	}
}

func TestRegistryDegradesOnOtherOS(t *testing.T) {
	fe := newFake()
	reg := registry.New(fe, platform.Distro{Family: "debian"})
	ctx := context.Background()
	foreign := "winget"
	if runtime.GOOS == "windows" {
		foreign = "apt"
	}
	m, ok := reg.Get(foreign)
	if !ok {
		t.Fatalf("%s should be a known manager", foreign)
	}
	if rep := m.Probe(ctx); rep.State != pkgmgr.UnsupportedOS {
		t.Errorf("%s on %s = %v, want unsupported-os", foreign, runtime.GOOS, rep.State)
	}
	results, err := m.Install(ctx, []pkgmgr.Spec{{Name: "x", Optional: true}}, pkgmgr.InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Status != pkgmgr.Skipped {
		t.Errorf("results = %+v", results)
	}
}

func TestKnownManagers(t *testing.T) {
	for _, name := range []string{"apt", "cargo", "npm", "winget", "scoop", "choco"} {
		if !pkgmgr.KnownManager(name) {
			t.Errorf("%s should be known", name)
		}
	}
	if pkgmgr.KnownManager("pip") {
		t.Error("pip should not be a known manager")
	}
}
