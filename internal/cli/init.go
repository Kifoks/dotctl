package cli

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
)

const gitignoreBody = `# dotctl
*.age.key
age.key
secrets/*.plain
manifest.toml.bak
.dotctl/
`

func newInitCmd(cfg *Config) *cobra.Command {
	var keyOut string
	var noKey bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a repo skeleton, manifest, and age key",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			home, err := cfg.homeDir(ctx)
			if err != nil {
				return err
			}
			repoRaw := cfg.RepoFlag
			if repoRaw == "" {
				wd, err := os.Getwd()
				if err != nil {
					return err
				}
				repoRaw = wd
			}
			repo, err := path.Expand(path.ExtPath(repoRaw), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
			if err != nil {
				return err
			}
			cfg.repo = repo
			if err := cfg.fsys.MkdirAll(ctx, repo, 0o755); err != nil {
				return err
			}

			mPath := repo.Join(manifest.FileName)
			exists, err := fs.Exists(ctx, cfg.fsys, mPath)
			if err != nil {
				return err
			}
			if exists {
				if !cfg.Force {
					return exitErr(2, "%s already exists (use --force to overwrite)", mPath)
				}
				// --force replaces the manifest. Keep the previous one so entries
				// that were already adopted are not lost.
				if old, readErr := cfg.fsys.ReadFile(ctx, mPath); readErr == nil {
					bakPath := mPath.Dir().Join(manifest.FileName + ".bak")
					if werr := cfg.fsys.WriteFile(ctx, bakPath, old, fs.WriteOptions{Mode: 0o644, Overwrite: true}); werr != nil {
						return exitErr(1, "back up existing manifest: %v", werr)
					}
					cfg.warn("%s existed; replaced it and saved the old one to %s", mPath, bakPath)
				}
			}

			m := &manifest.Manifest{
				Schema:         manifest.SchemaVersion,
				DefaultProfile: "personal",
				Scan: &manifest.ScanConfig{
					Include:  []string{"git", "shell", "editor", "ssh", "terminal"},
					MaxDepth: 3,
				},
				Secrets: &manifest.Secrets{},
			}

			if !noKey {
				key, identPath, err := ensureKey(ctx, cfg, home, keyOut)
				if err != nil {
					return err
				}
				m.Secrets.IdentityFile = identPath
				m.Secrets.Recipients = []string{key.Recipient}
			}

			if err := manifest.Save(ctx, cfg.fsys, mPath, m); err != nil {
				return err
			}
			if err := cfg.fsys.WriteFile(ctx, repo.Join(".gitignore"), []byte(gitignoreBody),
				fs.WriteOptions{Mode: 0o644, Overwrite: false}); err != nil {
				if !os.IsExist(err) {
					return err
				}
			}

			cfg.successf("Initialised dotctl repo at %s", repo)
			cfg.ui().Detail("manifest: %s", mPath)
			if m.Secrets.IdentityFile != "" {
				cfg.ui().Detail("identity: %s", m.Secrets.IdentityFile)
				cfg.ui().Detail("recipient: %s", m.Secrets.Recipients[0])
			}
			cfg.infof("Next: `dotctl scan --review`, then `dotctl apply --dry-run`.")
			return nil
		},
	}
	cmd.Flags().StringVar(&keyOut, "key-out", "", "identity file location (default: <config>/dotctl/age.key)")
	cmd.Flags().BoolVar(&noKey, "no-key", false, "do not create an age key")
	return cmd
}

// ensureKey loads an existing identity or creates a new one.
func ensureKey(ctx context.Context, cfg *Config, home path.AbsPath, out string) (crypto.Key, string, error) {
	var ident path.AbsPath
	if out != "" {
		abs, err := path.Expand(path.ExtPath(out), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return crypto.Key{}, "", err
		}
		ident = abs
	} else {
		base, err := cfg.platform().ConfigDir(ctx)
		if err != nil {
			return crypto.Key{}, "", err
		}
		ident = base.Join("age.key")
	}
	// Portable manifest form: prefer a variable that points at the file's
	// location, so the manifest works on other machines.
	portableStr := portablePath(ident, home)

	if ok, _ := fs.Exists(ctx, cfg.fsys, ident); ok {
		data, err := cfg.fsys.ReadFile(ctx, ident)
		if err != nil {
			return crypto.Key{}, "", err
		}
		key, err := keyFromIdentityFile(data)
		if err != nil {
			return crypto.Key{}, "", cryptoErr("existing identity file %s: %v", ident, err)
		}
		return key, portableStr, nil
	}

	key, err := crypto.GenerateKey()
	if err != nil {
		return crypto.Key{}, "", cryptoErr("%v", err)
	}
	if err := crypto.WriteIdentityFile(ctx, cfg.fsys, ident, key); err != nil {
		return crypto.Key{}, "", cryptoErr("write identity file: %v", err)
	}
	return key, portableStr, nil
}

func keyFromIdentityFile(data []byte) (crypto.Key, error) {
	lines := strings.Split(string(data), "\n")
	var key crypto.Key
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "AGE-SECRET-KEY-1") {
			key.Identity = line
		}
		if strings.HasPrefix(line, "# public key: ") {
			key.Recipient = strings.TrimPrefix(line, "# public key: ")
		}
	}
	if key.Identity == "" || key.Recipient == "" {
		return crypto.Key{}, fmt.Errorf("no AGE-SECRET-KEY found")
	}
	return key, nil
}

func cryptoErr(format string, args ...any) error {
	return exitErr(5, format, args...)
}

// portablePath renders a target path with the shortest matching environment
// variable prefix, so the manifest stays machine-independent.
//
// Only variables that exist on the host OS may be emitted: a placeholder that
// is not set here would make the manifest unusable on the next run. Windows
// therefore writes ${APPDATA} or ${USERPROFILE}, and POSIX writes ${HOME}.
func portablePath(target, home path.AbsPath) string {
	env := path.Env{Home: home.Native(), Lookup: os.LookupEnv}
	candidates := make([]portableCandidate, 0, 4)
	for _, name := range portablePathVars(runtime.GOOS) {
		v, ok := os.LookupEnv(name)
		if !ok || v == "" {
			continue
		}
		abs, err := path.Expand(path.ExtPath(v), env)
		if err != nil {
			continue
		}
		candidates = append(candidates, portableCandidate{env: name, base: abs})
	}
	return renderPortablePath(target, candidates)
}

// portableCandidate is an environment variable that can stand in for a path
// prefix.
type portableCandidate struct {
	env  string
	base path.AbsPath
}

// portablePathVars lists placeholders to try for goos, most specific first.
// Windows prefers the app-data root that holds dotctl's own files, then the
// user profile (which contains LOCALAPPDATA on a real machine); POSIX has the
// single home variable.
func portablePathVars(goos string) []string {
	if goos == "windows" {
		return []string{"APPDATA", "USERPROFILE", "LOCALAPPDATA", "HOME"}
	}
	return []string{"HOME"}
}

// renderPortablePath returns the first candidate whose base contains target,
// or the absolute path when no candidate matches.
func renderPortablePath(target path.AbsPath, candidates []portableCandidate) string {
	for _, c := range candidates {
		rel, err := target.RelTo(c.base)
		if err != nil || !rel.Valid() {
			continue
		}
		return "${" + c.env + "}/" + string(rel)
	}
	return target.String()
}
