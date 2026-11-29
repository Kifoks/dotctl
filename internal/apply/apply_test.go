package apply_test

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/template"
)

func newEngine(m fs.FS, repo path.AbsPath) *apply.Engine {
	return apply.New(apply.Engine{
		FS:       m,
		Repo:     repo,
		Home:     "/home/user",
		OS:       "linux",
		Arch:     "amd64",
		Profile:  "personal",
		Caps:     platform.Capabilities{Symlink: true, Hardlink: true, MaxPathLen: 4096},
		Renderer: template.New(template.Options{}),
	})
}

func resolvedWith(entries ...manifest.Entry) *manifest.Resolved {
	return &manifest.Resolved{
		Profile: "personal",
		OS:      "linux",
		Entries: entries,
		Vars:    map[string]any{},
		Settings: manifest.Settings{
			LinkStrategy: manifest.LinkCopy,
			Newline:      "preserve",
			OnConflict:   manifest.ConflictAbort,
		},
	}
}

func TestPlanApplyIdempotent(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("git/gitconfig"), "[user]\n\tname = Test\n", 0o644); err != nil {
		t.Fatal(err)
	}
	target := path.AbsPath("/home/user/.gitconfig")
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy,
		Newline: "preserve",
	}
	eng := newEngine(m, repo)
	r := resolvedWith(entry)

	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Changed() != 1 {
		t.Fatalf("changed = %d, want 1 (%+v)", plan.Changed(), plan.Entries)
	}
	diffs, err := eng.Diff(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	if diffs.Empty() {
		t.Fatal("expected a diff for a new file")
	}
	if _, err := eng.Apply(ctx, plan, apply.Options{}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, err := m.ReadFile(ctx, target)
	if err != nil || string(got) != "[user]\n\tname = Test\n" {
		t.Fatalf("target content = %q, %v", got, err)
	}

	plan2, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Changed() != 0 {
		t.Fatalf("second plan should be empty, got %+v", plan2.Entries)
	}
}

func TestApplyUnderDryRunFSWritesNothing(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("shell/bashrc"), "export A=1\n", 0o644); err != nil {
		t.Fatal(err)
	}
	dry := fs.NewDryRunFS(m)
	eng := newEngine(dry, repo)
	target := path.AbsPath("/home/user/.bashrc")
	r := resolvedWith(manifest.Entry{
		ID: "bashrc", Source: "shell/bashrc", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy,
	})
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Apply(ctx, plan, apply.Options{}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fs.Exists(ctx, m, target); ok {
		t.Fatal("dry run created the target for real")
	}
	if len(dry.Changes()) == 0 {
		t.Fatal("dry run recorded no changes")
	}
}

func TestModeOnlyChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows only tracks the read-only attribute; 0600 and 0644 are equivalent")
	}
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("ssh/config"), "Host *\n", 0o600); err != nil {
		t.Fatal(err)
	}
	target := path.AbsPath("/home/user/.ssh/config")
	if err := m.SeedFile(target, "Host *\n", 0o644); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(m, repo)
	r := resolvedWith(manifest.Entry{
		ID: "ssh_config", Source: "ssh/config", Target: target,
		Kind: manifest.KindFile, Mode: 0o600, Link: manifest.LinkCopy,
	})
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Changed() != 1 {
		t.Fatalf("changed = %d", plan.Changed())
	}
	action := plan.Entries[0].Actions[0]
	if action.Kind != apply.ActionChmod {
		t.Fatalf("action = %s, want chmod (%+v)", action.Kind, action)
	}
	if _, err := eng.Apply(ctx, plan, apply.Options{}); err != nil {
		t.Fatal(err)
	}
	info, err := m.Lstat(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode.Perm() != 0o600 {
		t.Errorf("mode = %04o, want 0600", info.Mode.Perm())
	}
}

func TestTemplateRendering(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("git/gitconfig.tmpl"),
		"[user]\n\temail = {{ .Vars.email }}\n\tos = {{ os }}\n", 0o644); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(m, repo)
	target := path.AbsPath("/home/user/.gitconfig")
	r := resolvedWith(manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig.tmpl", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy, Templated: true,
	})
	r.Vars["email"] = "me@example.com"
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := eng.Apply(ctx, plan, apply.Options{}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.ReadFile(ctx, target)
	want := "[user]\n\temail = me@example.com\n\tos = linux\n"
	if string(got) != want {
		t.Errorf("rendered = %q, want %q", got, want)
	}
}

func TestSymlinkStrategy(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	src := repo.Join("shell/zshrc")
	if err := m.SeedFile(src, "export Z=1\n", 0o644); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(m, repo)
	target := path.AbsPath("/home/user/.zshrc")
	r := resolvedWith(manifest.Entry{
		ID: "zshrc", Source: "shell/zshrc", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkSymlink,
	})
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Apply(ctx, plan, apply.Options{}); err != nil {
		t.Fatal(err)
	}
	info, err := m.Lstat(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != fs.KindSymlink || info.Link != src {
		t.Fatalf("link = %+v, want symlink to %s", info, src)
	}
	// Second plan: no changes, link already correct.
	plan2, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Changed() != 0 {
		t.Errorf("symlink not idempotent: %+v", plan2.Entries)
	}
}

func TestBackupRestore(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	target := path.AbsPath("/home/user/.bashrc")
	if err := m.SeedFile(target, "original\n", 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := m.Lstat(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	b := apply.NewBackup(m, "/home/user/.local/state/dotctl/backups")
	snap, err := b.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SaveTarget(ctx, snap, target, info); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteFile(ctx, target, []byte("changed\n"), fs.WriteOptions{Mode: 0o600, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	n, err := b.Restore(ctx, snap.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if n != 1 {
		t.Errorf("restored %d entries", n)
	}
	got, _ := m.ReadFile(ctx, target)
	if string(got) != "original\n" {
		t.Errorf("restored content = %q", got)
	}
}

func TestDiffDoesNotDependOnState(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	if err := m.SeedFile(repo.Join("f"), "b\nc\n", 0o644); err != nil {
		t.Fatal(err)
	}
	target := path.AbsPath("/home/user/f")
	if err := m.SeedFile(target, "a\nc\n", 0o644); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(m, repo)
	r := resolvedWith(manifest.Entry{
		ID: "f", Source: "f", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy,
	})
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := eng.Diff(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	text := diffs.String()
	if len(diffs.Files) != 1 || !diffs.Files[0].Binary && diffs.Files[0].Unified == "" {
		t.Fatalf("expected a unified diff, got %+v", diffs.Files)
	}
	if !contains(text, "-a") || !contains(text, "+b") {
		t.Errorf("diff missing changed lines:\n%s", text)
	}
}

func TestPlanMissingSourceFailsExplicitly(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(target, "name = x\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy,
	}
	eng := newEngine(m, repo)

	_, err := eng.Plan(ctx, resolvedWith(entry), apply.Options{})
	if err == nil {
		t.Fatal("plan succeeded with a missing source")
	}
	if !errors.Is(err, apply.ErrSourceMissing) {
		t.Errorf("error %v does not wrap ErrSourceMissing", err)
	}
	if !contains(err.Error(), "Source file missing in repo") {
		t.Errorf("error %q does not name the problem", err)
	}
	if !contains(err.Error(), "--adopt-missing") {
		t.Errorf("error %q should suggest --adopt-missing", err)
	}
}

func TestAdoptMissingCopiesTargetIntoRepo(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(target, "name = x\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy,
		Newline: "preserve",
	}
	eng := newEngine(m, repo)
	r := resolvedWith(entry)

	adopted, warnings, err := eng.AdoptMissing(ctx, r, nil)
	if err != nil {
		t.Fatalf("adopt missing: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	if len(adopted) != 1 || adopted[0].EntryID != "gitconfig" {
		t.Fatalf("adopted = %+v", adopted)
	}
	got, err := m.ReadFile(ctx, repo.Join("git/gitconfig"))
	if err != nil || string(got) != "name = x\n" {
		t.Fatalf("repo source = %q, %v", got, err)
	}

	// With the source present, planning succeeds and needs no action.
	plan, err := eng.Plan(ctx, r, apply.Options{})
	if err != nil {
		t.Fatalf("plan after adopt: %v", err)
	}
	if plan.Changed() != 0 {
		t.Errorf("plan after adopt changed %d entries", plan.Changed())
	}
}

func TestAdoptMissingSkipsEncryptedAndTemplated(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	target := path.AbsPath("/home/user/.npmrc")
	if err := m.SeedFile(target, "token = x\n", 0o600); err != nil {
		t.Fatal(err)
	}
	eng := newEngine(m, repo)
	r := resolvedWith(
		manifest.Entry{ID: "enc", Source: "secrets/enc.age", Target: target,
			Kind: manifest.KindFile, Encrypted: true, Link: manifest.LinkCopy},
		manifest.Entry{ID: "tmpl", Source: "templates/tmpl", Target: target,
			Kind: manifest.KindFile, Templated: true, Link: manifest.LinkCopy},
	)

	adopted, warnings, err := eng.AdoptMissing(ctx, r, nil)
	if err != nil {
		t.Fatalf("adopt missing: %v", err)
	}
	if len(adopted) != 0 {
		t.Errorf("adopted %+v, want none", adopted)
	}
	if len(warnings) != 2 {
		t.Errorf("warnings = %v, want two", warnings)
	}
	if _, err := eng.Plan(ctx, r, apply.Options{}); !errors.Is(err, apply.ErrSourceMissing) {
		t.Errorf("plan error = %v, want ErrSourceMissing", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
