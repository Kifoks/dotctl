package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

type editOptions struct {
	apply bool
}

func newEditCmd(cfg *Config) *cobra.Command {
	opts := &editOptions{}
	cmd := &cobra.Command{
		Use:   "edit <entry-id|source>",
		Short: "Edit an entry's source file in your editor",
		Long: "Open the repository source of one entry in $VISUAL or $EDITOR.\n\n" +
			"Encrypted sources are decrypted to a private temporary file and\n" +
			"re-encrypted after the editor exits; the plaintext never lands in the\n" +
			"repository. With --apply the edited entry is previewed and applied.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEdit(cmd.Context(), cfg, args[0], *opts)
		},
	}
	cmd.Flags().BoolVar(&opts.apply, "apply", false, "preview and apply this entry after saving")
	return cmd
}

func runEdit(ctx context.Context, cfg *Config, ref string, opts editOptions) error {
	r, err := cfg.resolveManifest(ctx)
	if err != nil {
		return err
	}
	entry, err := findEditEntry(r, ref)
	if err != nil {
		return err
	}
	if entry.Kind == manifest.KindTree {
		return hintExit(2, "edit the files inside the tree directly; dotctl applies the whole directory",
			"edit: %s is a directory entry", entry.ID)
	}
	source := cfg.repo.Join(entry.Source)
	info, err := cfg.fsys.Lstat(ctx, source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hintExit(2, "run `dotctl apply --adopt-missing` to import the system file first",
				"edit: source %s is missing", source)
		}
		return exitErr(1, "edit: stat %s: %v", source, err)
	}
	if info.Kind != fs.KindFile {
		return exitErr(2, "edit: source %s is a %s", source, info.Kind)
	}

	if cfg.DryRun {
		if entry.Encrypted {
			cfg.infof("would decrypt and edit %s", source)
		} else {
			cfg.infof("would edit %s", source)
		}
		return nil
	}

	if entry.Encrypted {
		return editEncrypted(ctx, cfg, r, entry, source, info, opts)
	}

	before, err := cfg.fsys.ReadFile(ctx, source)
	if err != nil {
		return exitErr(1, "edit: read %s: %v", source, err)
	}
	if err := cfg.openEditor(ctx, source.Native()); err != nil {
		return hint(exitErr(1, "editor failed: %v", err), "set $VISUAL or $EDITOR to a working editor")
	}
	after, err := cfg.fsys.ReadFile(ctx, source)
	if err != nil {
		return exitErr(1, "edit: read %s: %v", source, err)
	}
	if string(before) == string(after) {
		cfg.infof("no changes to %s", source)
		return nil
	}
	cfg.successf("edited %s", source)
	return finishEdit(ctx, cfg, entry, opts)
}

// editEncrypted decrypts an age source to a private temporary file, runs the
// editor there, and writes the ciphertext back only when the plaintext changed.
func editEncrypted(ctx context.Context, cfg *Config, r *manifest.Resolved, entry *manifest.Entry, source path.AbsPath, info fs.FileInfo, opts editOptions) error {
	eng, _, err := cfg.cryptoEngine(ctx, r)
	if err != nil {
		return err
	}
	if !eng.CanDecrypt() {
		return cryptoErr("cannot decrypt %s: no identity available", source)
	}
	cipher, err := cfg.fsys.ReadFile(ctx, source)
	if err != nil {
		return exitErr(1, "edit: read %s: %v", source, err)
	}
	plain, err := eng.DecryptBytes(ctx, cipher)
	if err != nil {
		return cryptoErr("%v", err)
	}
	defer zeroBytes(plain)

	tmp, err := os.CreateTemp("", "dotctl-edit-*")
	if err != nil {
		return exitErr(1, "edit: create temporary file: %v", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(plain); err != nil {
		_ = tmp.Close()
		return exitErr(1, "edit: write temporary file: %v", err)
	}
	if err := tmp.Close(); err != nil {
		return exitErr(1, "edit: close temporary file: %v", err)
	}

	if err := cfg.openEditor(ctx, tmpName); err != nil {
		return hint(exitErr(1, "editor failed: %v", err), "set $VISUAL or $EDITOR to a working editor")
	}
	edited, err := os.ReadFile(tmpName)
	if err != nil {
		return exitErr(1, "edit: read temporary file: %v", err)
	}
	defer zeroBytes(edited)
	if string(edited) == string(plain) {
		cfg.infof("no changes to %s", source)
		return nil
	}
	enc, err := eng.EncryptBytes(ctx, edited)
	if err != nil {
		return cryptoErr("%v", err)
	}
	mode := info.Mode.Perm()
	if mode == 0 {
		mode = 0o600
	}
	if err := cfg.fsys.WriteFile(ctx, source, enc, fs.WriteOptions{Mode: mode, Overwrite: true}); err != nil {
		return exitErr(1, "edit: write %s: %v", source, err)
	}
	cfg.successf("edited %s", source)
	return finishEdit(ctx, cfg, entry, opts)
}

// finishEdit either previews and applies the edited entry or prints the next
// step.
func finishEdit(ctx context.Context, cfg *Config, entry *manifest.Entry, opts editOptions) error {
	if !opts.apply {
		cfg.infof("run `dotctl apply --only %s` to publish the change", entry.ID)
		return nil
	}
	cfg.infof("previewing %s", entry.ID)
	// Re-applying one edited file has nothing to do with package installs.
	return runApply(ctx, cfg, &applyFlags{only: []string{entry.ID}, skipPackages: true})
}

func findEditEntry(r *manifest.Resolved, ref string) (*manifest.Entry, error) {
	for i := range r.Entries {
		e := &r.Entries[i]
		if e.ID == ref || string(e.Source) == ref {
			return e, nil
		}
	}
	ids := make([]string, 0, len(r.Entries))
	for _, e := range r.Entries {
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 {
		return nil, hintExit(2, "the manifest has no entries; run `dotctl scan --write` or add one by hand",
			"edit: no entry matches %q", ref)
	}
	return nil, hintExit(2, "available entries: "+strings.Join(ids, ", "),
		"edit: no entry matches %q", ref)
}

// openEditor launches $VISUAL or $EDITOR on path. The editor is an explicit
// external process, not a filesystem operation, so it bypasses the fs
// abstraction; dry-run is handled before this point.
func (c *Config) openEditor(ctx context.Context, path string) error {
	if c.Editor != nil {
		return c.Editor(path)
	}
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	if editor == "" {
		if runtime.GOOS == "windows" {
			editor = "notepad.exe"
		} else {
			editor = "vi"
		}
	}
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		return fmt.Errorf("no editor command configured")
	}
	args := append(append([]string{}, fields[1:]...), path)
	cmd := exec.CommandContext(ctx, fields[0], args...)
	cmd.Stdin = c.In
	if cmd.Stdin == nil {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout = c.Out
	cmd.Stderr = c.Err
	return cmd.Run()
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
