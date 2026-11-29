package apply

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/dotctl/dotctl/internal/fs/memfs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/template"
)

func testPlanEngine(t *testing.T, m *memfs.FS, repo path.AbsPath, st *Store) *Engine {
	t.Helper()
	return New(Engine{
		FS:       m,
		Repo:     repo,
		Home:     "/home/user",
		OS:       "linux",
		Arch:     "amd64",
		Profile:  "personal",
		Caps:     platform.Capabilities{Symlink: true, Hardlink: true, MaxPathLen: 4096},
		Renderer: template.New(template.Options{}),
		State:    st,
	})
}

func testPlanResolved(entry manifest.Entry) *manifest.Resolved {
	return &manifest.Resolved{
		Profile: "personal",
		OS:      "linux",
		Entries: []manifest.Entry{entry},
		Vars:    map[string]any{},
		Settings: manifest.Settings{
			LinkStrategy: manifest.LinkCopy,
			Newline:      "preserve",
			OnConflict:   manifest.ConflictAbort,
		},
	}
}

// TestPlanIgnoresStateCache reproduces the reported failure: the state store
// claims the target already matches, but the real target file differs from the
// real repository source. Plan must trust the filesystem.
func TestPlanIgnoresStateCache(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	sourceData := "name = FromRepo\n"
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(repo.Join("git/gitconfig"), sourceData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(target, "name = FromSystem\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy, Newline: "preserve",
	}

	// A lying cache: it says the target holds exactly the source bytes.
	st := NewState()
	st.Entries["gitconfig"] = EntryState{
		Target: target.String(), Kind: "file",
		SHA256: Hash([]byte(sourceData)), SourceID: "gitconfig",
	}
	eng := testPlanEngine(t, m, repo, &Store{state: st})

	plan, err := eng.Plan(ctx, testPlanResolved(entry), Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Changed() != 1 {
		t.Fatalf("changed = %d, want 1; plan ignored the real filesystem", plan.Changed())
	}
	if got := plan.Entries[0].Actions[0].Kind; got != ActionWrite {
		t.Errorf("action = %q, want write", got)
	}
}

// TestPlanDoesNotTrustStateOnMatch is the inverse: a stale cache that disagrees
// must not invent a change when source and target bytes are identical.
func TestPlanDoesNotTrustStateOnMatch(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	data := "name = Same\n"
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(repo.Join("git/gitconfig"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy, Newline: "preserve",
	}
	st := NewState()
	st.Entries["gitconfig"] = EntryState{
		Target: target.String(), Kind: "file",
		SHA256:   "0000000000000000000000000000000000000000000000000000000000000000",
		SourceID: "gitconfig",
	}
	eng := testPlanEngine(t, m, repo, &Store{state: st})

	plan, err := eng.Plan(ctx, testPlanResolved(entry), Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Changed() != 0 {
		t.Fatalf("changed = %d, want 0; plan invented a change", plan.Changed())
	}
}

// TestPlanLogsAbsolutePathsAndHashes checks the debug trail names the exact
// files being compared.
func TestPlanLogsAbsolutePathsAndHashes(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(repo.Join("git/gitconfig"), "a\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(target, "b\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy, Newline: "preserve",
	}
	var buf bytes.Buffer
	eng := testPlanEngine(t, m, repo, nil)
	eng.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	if _, err := eng.Plan(ctx, testPlanResolved(entry), Options{}); err != nil {
		t.Fatalf("plan: %v", err)
	}
	logged := buf.String()
	for _, want := range []string{
		"/repo/git/gitconfig",
		"/home/user/.gitconfig",
		"source_sha256",
		"target_sha256",
		"equal=false",
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("debug log missing %q:\n%s", want, logged)
		}
	}
}

// TestPlanDetectsRepoSourceEdit covers the other direction: the repository
// source changed, the target did not, so apply must rewrite the target.
func TestPlanDetectsRepoSourceEdit(t *testing.T) {
	ctx := context.Background()
	m := memfs.New()
	repo := path.AbsPath("/repo")
	target := path.AbsPath("/home/user/.gitconfig")
	if err := m.SeedFile(repo.Join("git/gitconfig"), "new\n", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SeedFile(target, "old\n", 0o644); err != nil {
		t.Fatal(err)
	}
	entry := manifest.Entry{
		ID: "gitconfig", Source: "git/gitconfig", Target: target,
		Kind: manifest.KindFile, Mode: 0o644, Link: manifest.LinkCopy, Newline: "preserve",
	}
	eng := testPlanEngine(t, m, repo, nil)
	plan, err := eng.Plan(ctx, testPlanResolved(entry), Options{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Changed() != 1 {
		t.Fatalf("changed = %d, want 1", plan.Changed())
	}
	if _, err := eng.Apply(ctx, plan, Options{}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, err := m.ReadFile(ctx, target)
	if err != nil || string(got) != "new\n" {
		t.Fatalf("target after apply = %q, %v", got, err)
	}
}
