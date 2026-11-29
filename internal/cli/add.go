package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"filippo.io/age"
	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

// addOptions are the flags of `dotctl add`.
type addOptions struct {
	encrypt  bool
	template bool
}

func newAddCmd(cfg *Config) *cobra.Command {
	opts := &addOptions{}
	cmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Adopt an existing file into the repository",
		Long: "Copy a local file into the dotfiles repository, add a [[dotfiles]]\n" +
			"entry for it, and (with --encrypt) store it as age ciphertext.\n\n" +
			"If the target path is already managed by the manifest the command\n" +
			"does nothing and exits successfully, so it is safe to re-run.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAdd(cmd.Context(), cfg, args[0], *opts)
		},
	}
	cmd.Flags().BoolVar(&opts.encrypt, "encrypt", false, "encrypt the copied file with age")
	cmd.Flags().BoolVar(&opts.template, "template", false, "mark the copied file as a template")
	return cmd
}

func runAdd(ctx context.Context, cfg *Config, raw string, opts addOptions) error {
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return err
	}
	sourcePath, err := resolveAddPath(raw, home)
	if err != nil {
		return exitErr(2, "add: %v", err)
	}

	m, err := cfg.loadManifest(ctx)
	if err != nil {
		return err
	}
	osName := string(cfg.platform().OS())

	// Idempotency: a target already described by any entry (regardless of
	// profile or enabled state) means there is nothing to adopt.
	if d, ok := findManagedTarget(m, sourcePath, home, osName); ok {
		return reportAlreadyManaged(cfg, d, sourcePath)
	}

	info, err := cfg.fsys.Stat(ctx, sourcePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return hintExit(2, "check the path, or run `dotctl scan --review` to see what exists",
				"add: %s does not exist", sourcePath)
		}
		return hint(exitErr(1, "add: stat %s: %v", sourcePath, err), "check the path and its permissions")
	}
	if info.Kind != fs.KindFile {
		return hintExit(2, "only regular files can be added; manage a directory in manifest.toml with kind = \"tree\"",
			"add: %s is a %s", sourcePath, info.Kind)
	}
	data, err := cfg.fsys.ReadFile(ctx, sourcePath)
	if err != nil {
		return hint(exitErr(1, "add: read %s: %v", sourcePath, err), "check that the file is readable by your user")
	}

	class := classifyAddSource(ctx, cfg, sourcePath, home)
	sourceRel := class.source
	if opts.template {
		sourceRel = path.RelPath(string(sourceRel) + ".tmpl")
	}
	if opts.encrypt {
		sourceRel = path.RelPath(string(sourceRel) + ".age")
	}
	sourceRel, err = uniqueSource(ctx, cfg.fsys, cfg.repo, m, sourceRel)
	if err != nil {
		return exitErr(1, "add: %v", err)
	}
	if !sourceRel.Valid() {
		return exitErr(2, "add: cannot derive a valid repository path from %s", sourcePath.Base())
	}
	id := uniqueEntryID(m, manifest.EffectiveID(manifest.Dotfile{Source: string(sourceRel)}))

	entry := manifest.Dotfile{
		ID:        id,
		Source:    string(sourceRel),
		Target:    adoptTarget(sourcePath, home, osName),
		Templated: opts.template,
		Encrypted: opts.encrypt,
		Mode:      addMode(info, class, opts.encrypt),
		Tags:      class.tags,
	}
	m.Dotfiles = append(m.Dotfiles, entry)
	var enc crypto.Engine
	if opts.encrypt {
		// Check recipients before validation so a missing key is reported as a
		// secret error (exit 5) rather than a manifest error.
		enc, err = addEncryptionEngine(m.Secrets)
		if err != nil {
			m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
			return err
		}
	}
	if err := m.Validate(); err != nil {
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return hint(exitErr(2, "%v", err), "run `dotctl validate` to see every manifest problem")
	}
	manifestData, err := manifest.Encode(m)
	if err != nil {
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return hint(exitErr(2, "%v", err), "run `dotctl validate` to see every manifest problem")
	}

	// Encrypt before anything is written, so a key or recipient problem never
	// leaves a half-adopted entry behind.
	payload := data
	if enc != nil {
		payload, err = enc.EncryptBytes(ctx, data)
		if err != nil {
			m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
			return cryptoErr("%v", err)
		}
	}

	mPath, err := cfg.manifestPath(ctx)
	if err != nil {
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return err
	}
	sourceAbs := cfg.repo.Join(sourceRel)
	writeMode := os.FileMode(0o644)
	if opts.encrypt || class.secret {
		writeMode = 0o600
	}
	if err := cfg.fsys.MkdirAll(ctx, sourceAbs.Dir(), 0o755); err != nil {
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return exitErr(1, "add: create %s: %v", sourceAbs.Dir(), err)
	}
	if err := cfg.fsys.WriteFile(ctx, sourceAbs, payload, fs.WriteOptions{Mode: writeMode, Overwrite: false}); err != nil {
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		if errors.Is(err, os.ErrExist) {
			return hintExit(2, "remove the existing file or choose a different source name",
				"add: %s already exists", sourceAbs)
		}
		return exitErr(1, "add: write %s: %v", sourceAbs, err)
	}

	// Keep a backup of the manifest, matching `scan --write`.
	if old, err := cfg.fsys.ReadFile(ctx, mPath); err == nil {
		if werr := cfg.fsys.WriteFile(ctx, mPath.Dir().Join(manifest.FileName+".bak"), old,
			fs.WriteOptions{Mode: 0o644, Overwrite: true}); werr != nil {
			cfg.warn("add: backup manifest: %v", werr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		if rerr := cfg.fsys.Remove(ctx, sourceAbs); rerr != nil {
			return exitErr(1, "add: remove %s: %v", sourceAbs, rerr)
		}
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return exitErr(1, "add: read manifest: %v", err)
	}
	if err := cfg.fsys.WriteFile(ctx, mPath, manifestData, fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
		// Do not leave an unreferenced copy behind if the manifest cannot be
		// updated.
		if rerr := cfg.fsys.Remove(ctx, sourceAbs); rerr != nil {
			return exitErr(1, "add: remove %s: %v", sourceAbs, rerr)
		}
		m.Dotfiles = m.Dotfiles[:len(m.Dotfiles)-1]
		return exitErr(1, "add: write manifest: %v", err)
	}
	cfg.manifest = m

	if class.secret && !opts.encrypt {
		cfg.warn("%s looks like a secret and was copied in plaintext to %s; re-add it with --encrypt before committing", sourcePath, sourceRel)
	}
	return reportAdded(cfg, entry)
}

// resolveAddPath expands ~ / ${VAR} and treats a relative argument as relative
// to the current working directory.
func resolveAddPath(raw string, home path.AbsPath) (path.AbsPath, error) {
	env := path.Env{Home: home.Native(), Lookup: os.LookupEnv}
	abs, err := path.Expand(path.ExtPath(raw), env)
	if err == nil {
		return abs, nil
	}
	if !errors.Is(err, path.ErrNotAbsolute) {
		return "", err
	}
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		return "", err
	}
	base, baseErr := path.Expand(path.ExtPath(cwd), env)
	if baseErr != nil {
		return "", err
	}
	rel := path.RelPath(strings.ReplaceAll(raw, `\`, "/"))
	if !rel.Valid() {
		return "", err
	}
	return base.Join(rel), nil
}

// adoptTarget renders the entry target portably, using the same variable
// convention as scan (${HOME} on Linux, ${USERPROFILE} on Windows).
func adoptTarget(target, home path.AbsPath, osName string) string {
	prefix := "${HOME}"
	if osName == "windows" {
		prefix = "${USERPROFILE}"
	}
	rel, err := target.RelTo(home)
	if err != nil || !rel.Valid() {
		return target.String()
	}
	return prefix + "/" + string(rel)
}

// findManagedTarget reports the entry whose resolved target matches p on this
// OS, whether it comes from the base entry or an OS overlay.
func findManagedTarget(m *manifest.Manifest, p path.AbsPath, home path.AbsPath, osName string) (manifest.Dotfile, bool) {
	env := path.Env{Home: home.Native(), Lookup: os.LookupEnv}
	for _, d := range m.Dotfiles {
		for _, raw := range entryTargets(d, osName) {
			abs, err := path.Expand(path.ExtPath(raw), env)
			if err != nil {
				continue
			}
			if abs.Equal(p) {
				return d, true
			}
		}
	}
	return manifest.Dotfile{}, false
}

func entryTargets(d manifest.Dotfile, osName string) []string {
	out := []string{d.Target}
	ov := d.Linux
	if osName == "windows" {
		ov = d.Windows
	}
	if ov != nil && ov.Target != "" {
		out = append(out, ov.Target)
	}
	return out
}

func uniqueEntryID(m *manifest.Manifest, base string) string {
	if base == "" {
		base = "entry"
	}
	used := make(map[string]bool, len(m.Dotfiles))
	for _, d := range m.Dotfiles {
		used[manifest.EffectiveID(d)] = true
	}
	id := base
	for i := 2; used[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

// uniqueSource returns desired, or a numbered variant, so that an existing
// repository file is never overwritten by an adoption.
func uniqueSource(ctx context.Context, f fs.FS, repo path.AbsPath, m *manifest.Manifest, desired path.RelPath) (path.RelPath, error) {
	used := map[string]bool{}
	add := func(rel string) {
		if rel == "" {
			return
		}
		used[repo.Join(path.RelPath(strings.ReplaceAll(rel, `\`, "/"))).Key()] = true
	}
	for _, d := range m.Dotfiles {
		add(d.Source)
		if d.Windows != nil {
			add(d.Windows.Source)
		}
		if d.Linux != nil {
			add(d.Linux.Source)
		}
	}

	stem, suffix := splitSourceSuffixes(string(desired))
	for i := 1; ; i++ {
		candidate := desired
		if i > 1 {
			candidate = path.RelPath(fmt.Sprintf("%s-%d%s", stem, i, suffix))
		}
		if used[repo.Join(candidate).Key()] {
			continue
		}
		exists, err := fs.Exists(ctx, f, repo.Join(candidate))
		if err != nil {
			return "", err
		}
		if exists {
			continue
		}
		return candidate, nil
	}
}

// splitSourceSuffixes separates the .tmpl/.age suffixes so a numbered variant
// stays a template/ciphertext (npmrc-2.tmpl.age, not npmrc.tmpl-2.age).
func splitSourceSuffixes(s string) (stem, suffix string) {
	for {
		switch {
		case strings.HasSuffix(s, ".age"):
			suffix = ".age" + suffix
			s = strings.TrimSuffix(s, ".age")
		case strings.HasSuffix(s, ".tmpl"):
			suffix = ".tmpl" + suffix
			s = strings.TrimSuffix(s, ".tmpl")
		default:
			return s, suffix
		}
	}
}

func addMode(info fs.FileInfo, class adoptClass, encrypted bool) string {
	if encrypted || class.secret {
		return "0600"
	}
	if info.Mode.Perm()&0o111 != 0 {
		return "0755"
	}
	return "0644"
}

// addEncryptionEngine builds an encrypt-only age engine (no identities and no
// vault needed, which is what `add --encrypt` requires).
func addEncryptionEngine(secrets *manifest.Secrets) (crypto.Engine, error) {
	if secrets == nil {
		return nil, cryptoErr("--encrypt requires a [secrets] section with a recipient; run `dotctl init` or set secrets.recipients")
	}
	if secrets.Passphrase {
		password := os.Getenv(crypto.EnvPassword)
		if password == "" {
			return nil, cryptoErr("passphrase mode is enabled; set %s to encrypt non-interactively", crypto.EnvPassword)
		}
		rec, err := crypto.ScryptRecipient(password)
		if err != nil {
			return nil, cryptoErr("%v", err)
		}
		return crypto.New([]age.Recipient{rec}, nil, true), nil
	}
	if len(secrets.Recipients) == 0 {
		return nil, cryptoErr("[secrets]: no recipients configured; run `dotctl init` or set secrets.recipients")
	}
	recipients, err := crypto.ParseRecipients(secrets.Recipients)
	if err != nil {
		return nil, cryptoErr("%v", err)
	}
	return crypto.New(recipients, nil, true), nil
}

func reportAlreadyManaged(cfg *Config, d manifest.Dotfile, target path.AbsPath) error {
	id := manifest.EffectiveID(d)
	if cfg.JSON {
		return cfg.printJSON(map[string]any{
			"already_managed": true,
			"id":              id,
			"source":          d.Source,
			"target":          target.String(),
		})
	}
	cfg.infof("%s is already managed as %q (source %s); nothing to do", target, id, d.Source)
	return nil
}

func reportAdded(cfg *Config, d manifest.Dotfile) error {
	if cfg.JSON {
		return cfg.printJSON(map[string]any{
			"added":     !cfg.DryRun,
			"dry_run":   cfg.DryRun,
			"id":        d.ID,
			"source":    d.Source,
			"target":    d.Target,
			"encrypted": d.Encrypted,
			"templated": d.Templated,
			"mode":      d.Mode,
			"tags":      d.Tags,
		})
	}
	verb := "added"
	if cfg.DryRun {
		verb = "would add"
	}
	cfg.successf("%s %s", verb, d.ID)
	cfg.ui().Detail("source: %s", d.Source)
	cfg.ui().Detail("target: %s", d.Target)
	if d.Encrypted {
		cfg.ui().Detail("encrypted: age")
	}
	if d.Templated {
		cfg.ui().Detail("template: yes")
	}
	if !cfg.DryRun {
		cfg.infof("Run `dotctl apply` to deploy it.")
	}
	return nil
}
