package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"filippo.io/age"
	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

type secretRekeyOptions struct {
	recipient string
	generate  bool
	keyOut    string
}

func newSecretRekeyCmd(cfg *Config) *cobra.Command {
	opts := &secretRekeyOptions{}
	cmd := &cobra.Command{
		Use:   "rekey",
		Short: "Re-encrypt the vault and all .age files for a new recipient",
		Long: "Decrypt the vault and every .age file in the repository with the current\n" +
			"identity, re-encrypt them for a new public key, and update\n" +
			"secrets.recipients in manifest.toml.\n\n" +
			"Pass --recipient <age1...> or --generate. With neither flag the command\n" +
			"asks for a recipient; entering \"generate\" creates a new key pair.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSecretRekey(cmd.Context(), cfg, *opts)
		},
	}
	cmd.Flags().StringVar(&opts.recipient, "recipient", "", "new age public key (age1...)")
	cmd.Flags().BoolVar(&opts.generate, "generate", false, "generate a new age key pair")
	cmd.Flags().StringVar(&opts.keyOut, "key-out", "", "where to write a generated identity file")
	return cmd
}

func runSecretRekey(ctx context.Context, cfg *Config, opts secretRekeyOptions) error {
	if opts.generate && strings.TrimSpace(opts.recipient) != "" {
		return exitErr(2, "secret rekey: --generate and --recipient are mutually exclusive")
	}
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return err
	}
	r, err := cfg.resolveManifest(ctx)
	if err != nil {
		return err
	}
	eng, err := cfg.rekeyDecryptEngine(ctx, r)
	if err != nil {
		return err
	}
	if !eng.CanDecrypt() {
		return cryptoErr("rekey needs the current private identity, but none is configured")
	}

	newRecipient := strings.TrimSpace(opts.recipient)
	generate := opts.generate
	if newRecipient == "" && !generate {
		if cfg.Yes {
			return exitErr(2, "secret rekey: --yes requires --recipient or --generate")
		}
		newRecipient, generate, err = promptRekeyRecipient(cfg, r.Secrets.Recipients)
		if err != nil {
			return err
		}
	}

	var newRecipients []age.Recipient
	var generatedIdentity path.AbsPath
	if generate {
		key, err := crypto.GenerateKey()
		if err != nil {
			return cryptoErr("%v", err)
		}
		identityPath, err := cfg.rekeyIdentityPath(ctx, r, opts.keyOut)
		if err != nil {
			return err
		}
		if opts.keyOut != "" {
			if ok, err := fs.Exists(ctx, cfg.fsys, identityPath); err != nil {
				return err
			} else if ok {
				return exitErr(2, "secret rekey: identity file %s already exists; choose another --key-out", identityPath)
			}
		}
		if err := crypto.WriteIdentityFile(ctx, cfg.fsys, identityPath, key); err != nil {
			return cryptoErr("write generated identity: %v", err)
		}
		generatedIdentity = identityPath
		newRecipient = key.Recipient
		if newRecipients, err = crypto.ParseRecipients([]string{newRecipient}); err != nil {
			return cryptoErr("%v", err)
		}
		cfg.successf("generated a new age key pair")
		cfg.ui().Detail("identity: %s", identityPath)
		cfg.ui().Detail("recipient: %s", newRecipient)
	} else {
		if newRecipients, err = crypto.ParseRecipients([]string{newRecipient}); err != nil {
			return cryptoErr("%v", err)
		}
		// Store age's canonical textual form when the recipient exposes one.
		if s, ok := newRecipients[0].(fmt.Stringer); ok {
			newRecipient = s.String()
		}
	}

	files, err := collectAgeFiles(ctx, cfg.fsys, cfg.repo)
	if err != nil {
		return exitErr(1, "secret rekey: scan repository: %v", err)
	}
	if generatedIdentity != "" {
		kept := files[:0]
		for _, f := range files {
			if !f.Equal(generatedIdentity) {
				kept = append(kept, f)
			}
		}
		files = kept
	}
	var vaultPath path.AbsPath
	if r.Secrets.Vault != "" {
		vaultPath, err = cfg.resolveRepoRelative(ctx, r.Secrets.Vault)
		if err != nil {
			return cryptoErr("secrets.vault: %v", err)
		}
		if ok, err := fs.Exists(ctx, cfg.fsys, vaultPath); err != nil {
			return exitErr(1, "secret rekey: %v", err)
		} else if !ok {
			cfg.warn("vault %s does not exist; skipping it", vaultPath)
			vaultPath = ""
		}
	}

	report, err := eng.Rekey(ctx, crypto.RekeyOptions{
		FS:            cfg.fsys,
		NewRecipients: newRecipients,
		Vault:         vaultPath,
		Files:         files,
	})
	if err != nil {
		return cryptoErr("rekey: %v", err)
	}

	// Update the manifest only after every ciphertext file was rewritten.
	m := r.Manifest
	if m.Secrets == nil {
		m.Secrets = &manifest.Secrets{}
	}
	m.Secrets.Recipients = []string{newRecipient}
	// Rekeying to a public key replaces passphrase mode.
	m.Secrets.Passphrase = false
	if generatedIdentity != "" {
		m.Secrets.IdentityFile = portablePath(generatedIdentity, home)
	}
	if err := m.Validate(); err != nil {
		return exitErr(2, "%v", err)
	}
	manifestData, err := manifest.Encode(m)
	if err != nil {
		return exitErr(2, "%v", err)
	}
	mPath, err := cfg.manifestPath(ctx)
	if err != nil {
		return err
	}
	if old, err := cfg.fsys.ReadFile(ctx, mPath); err == nil {
		if werr := cfg.fsys.WriteFile(ctx, mPath.Dir().Join(manifest.FileName+".bak"), old,
			fs.WriteOptions{Mode: 0o644, Overwrite: true}); werr != nil {
			cfg.warn("secret rekey: backup manifest: %v", werr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return exitErr(1, "secret rekey: ciphertext was rekeyed to %s but reading the manifest failed: %v", newRecipient, err)
	}
	if err := cfg.fsys.WriteFile(ctx, mPath, manifestData, fs.WriteOptions{Mode: 0o644, Overwrite: true}); err != nil {
		return exitErr(1, "secret rekey: ciphertext was rekeyed to %s but writing the manifest failed: %v", newRecipient, err)
	}
	cfg.manifest = m

	if err := reportRekey(cfg, report, newRecipient, generatedIdentity, cfg.repo); err != nil {
		return err
	}
	return nil
}

// rekeyDecryptEngine builds an engine with only the current identities. Unlike
// cryptoEngine it does not require old recipients or a loadable vault: rekey
// only needs to decrypt, and the new recipient is supplied separately.
func (c *Config) rekeyDecryptEngine(ctx context.Context, r *manifest.Resolved) (crypto.Engine, error) {
	home, err := c.homeDir(ctx)
	if err != nil {
		return nil, err
	}
	password := os.Getenv(crypto.EnvPassword)
	var identities []age.Identity
	if r.Secrets.Passphrase {
		if password == "" {
			return nil, cryptoErr("passphrase mode is enabled; set %s to decrypt non-interactively", crypto.EnvPassword)
		}
		id, err := age.NewScryptIdentity(password)
		if err != nil {
			return nil, cryptoErr("%v", err)
		}
		identities = append(identities, id)
	}

	kr := &crypto.Keyring{AllowInsecure: false, Password: password}
	if r.Secrets.IdentityFile != "" {
		abs, err := path.Expand(path.ExtPath(r.Secrets.IdentityFile),
			path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return nil, cryptoErr("secrets.identity_file: %v", err)
		}
		kr.IdentityFile = abs
	}
	ids, idErr := kr.Identities(ctx, c.fsys)
	if idErr == nil {
		identities = append(identities, ids...)
	} else if len(identities) == 0 {
		return nil, cryptoErr("no private identity available: %v", idErr)
	}
	return crypto.New(nil, identities, true), nil
}

// promptRekeyRecipient asks for a recipient, or "generate" for a new key pair.
func promptRekeyRecipient(cfg *Config, current []string) (recipient string, generate bool, err error) {
	if cfg.In == nil {
		return "", false, exitErr(2, "secret rekey: no input available; pass --recipient or --generate")
	}
	if len(current) > 0 {
		cfg.printf("current recipients: %s\n", strings.Join(current, ", "))
	}
	cfg.printf("new age recipient (age1...) or 'generate' for a new key pair: ")
	reader := bufio.NewReader(cfg.In)
	line, readErr := reader.ReadString('\n')
	if readErr != nil && strings.TrimSpace(line) == "" {
		return "", false, exitErr(2, "secret rekey: no recipient provided")
	}
	line = strings.TrimSpace(line)
	switch strings.ToLower(line) {
	case "generate", "new", "g":
		return "", true, nil
	case "":
		return "", false, exitErr(2, "secret rekey: no recipient provided")
	}
	return line, false, nil
}

// rekeyIdentityPath resolves where a generated identity should be written.
// With no explicit --key-out it uses <identity_file>.new (or the config dir),
// so the old key stays available for rollback.
func (c *Config) rekeyIdentityPath(ctx context.Context, r *manifest.Resolved, keyOut string) (path.AbsPath, error) {
	home, err := c.homeDir(ctx)
	if err != nil {
		return "", err
	}
	if keyOut != "" {
		return path.Expand(path.ExtPath(keyOut), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	}
	var base path.AbsPath
	if r.Secrets.IdentityFile != "" {
		base, err = c.resolveRepoRelative(ctx, r.Secrets.IdentityFile)
		if err != nil {
			return "", exitErr(5, "secrets.identity_file: %v", err)
		}
	}
	if base == "" {
		dir, err := c.platform().ConfigDir(ctx)
		if err != nil {
			return "", err
		}
		base = dir.Join("age.key")
	}
	return uniqueNewIdentityPath(ctx, c.fsys, base), nil
}

func uniqueNewIdentityPath(ctx context.Context, f fs.FS, base path.AbsPath) path.AbsPath {
	candidate := path.AbsPath(base.String() + ".new")
	if ok, _ := fs.Exists(ctx, f, candidate); !ok {
		return candidate
	}
	for i := 2; ; i++ {
		candidate = path.AbsPath(fmt.Sprintf("%s-%d.new", base, i))
		if ok, _ := fs.Exists(ctx, f, candidate); !ok {
			return candidate
		}
	}
}

// collectAgeFiles returns every regular .age file in the repository, skipping
// VCS/state directories.
func collectAgeFiles(ctx context.Context, f fs.FS, repo path.AbsPath) ([]path.AbsPath, error) {
	var files []path.AbsPath
	err := f.WalkDir(ctx, repo, func(p path.AbsPath, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Kind == fs.KindDir {
			if rel, err := p.RelTo(repo); err == nil && rel.Valid() {
				switch strings.SplitN(string(rel), "/", 2)[0] {
				case ".git", ".dotctl":
					return fs.SkipDir
				}
			}
			return nil
		}
		if info.Kind != fs.KindFile {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(p.Base()), ".age") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].String() < files[j].String() })
	return files, nil
}

func reportRekey(cfg *Config, report crypto.RekeyReport, recipient string, identity path.AbsPath, repo path.AbsPath) error {
	if cfg.JSON {
		files := make([]string, 0, len(report.Files))
		for _, f := range report.Files {
			files = append(files, repoRel(repo, f))
		}
		out := map[string]any{
			"dry_run":    cfg.DryRun,
			"recipients": []string{recipient},
			"vault":      report.Vault,
			"files":      files,
		}
		if identity != "" {
			out["identity_file"] = identity.String()
		}
		return cfg.printJSON(out)
	}
	verb := "rekeyed"
	if cfg.DryRun {
		verb = "would rekey"
	}
	if report.Vault {
		cfg.successf("%s vault", verb)
	}
	for _, f := range report.Files {
		cfg.successf("%s %s", verb, repoRel(repo, f))
	}
	if !report.Vault && len(report.Files) == 0 {
		cfg.infof("no .age files found; only the manifest recipient changes")
	}
	cfg.successf("updated recipients in %s: %s", manifest.FileName, recipient)
	if identity != "" {
		cfg.infof("new identity: %s", identity)
		cfg.warn("keep the new identity secret and delete the old key only after verifying the new one works")
	} else {
		cfg.warn("make sure the private key for the new recipient is available (secrets.identity_file, %s, or %s) before running secret commands again", crypto.EnvKeyFile, crypto.EnvKey)
	}
	return nil
}

func repoRel(repo, p path.AbsPath) string {
	if rel, err := p.RelTo(repo); err == nil && rel.Valid() {
		return string(rel)
	}
	return p.String()
}
