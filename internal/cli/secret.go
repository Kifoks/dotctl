package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

func newSecretCmd(cfg *Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Manage age-encrypted secrets",
	}

	var keyOut string
	var keyringStore bool
	keygen := &cobra.Command{
		Use:   "keygen",
		Short: "Generate an age keypair",
		Long: "Generate an age keypair. With --out the private key is written to a\n" +
			"file with mode 0600; with --keyring it is stored in the OS keyring\n" +
			"(Windows Credential Manager or the Linux Secret Service) instead.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if keyOut != "" && keyringStore {
				return cryptoErr("use --out or --keyring, not both")
			}
			key, err := crypto.GenerateKey()
			if err != nil {
				return cryptoErr("%v", err)
			}
			if keyringStore {
				store := cfg.credStore()
				if store == nil {
					return cryptoErr("no OS keyring available on this platform")
				}
				if err := store.Set(cmd.Context(), crypto.KeyringService, crypto.KeyringAccount, key.Identity); err != nil {
					return cryptoErr("%v", err)
				}
				cfg.successf("stored the identity in %s", store.Name())
				cfg.infof("recipient: %s", key.Recipient)
				return nil
			}
			if keyOut == "" {
				cfg.printf("# recipient: %s\n", key.Recipient)
				cfg.printf("%s\n", key.Identity)
				cfg.warn("the private key above is secret; store it outside the repo")
				return nil
			}
			home, err := cfg.homeDir(cmd.Context())
			if err != nil {
				return err
			}
			abs, err := path.Expand(path.ExtPath(keyOut), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
			if err != nil {
				return err
			}
			if err := crypto.WriteIdentityFile(cmd.Context(), cfg.fsys, abs, key); err != nil {
				return cryptoErr("%v", err)
			}
			cfg.successf("wrote %s", abs)
			cfg.infof("recipient: %s", key.Recipient)
			return nil
		},
	}
	keygen.Flags().StringVar(&keyOut, "out", "", "identity file to create")
	keygen.Flags().BoolVar(&keyringStore, "keyring", false, "store the identity in the OS keyring instead of a file")

	var outFile string
	encrypt := &cobra.Command{
		Use:   "encrypt <file>",
		Short: "Encrypt a file into age ciphertext",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r, err := cfg.resolveManifest(ctx)
			if err != nil {
				return err
			}
			eng, _, err := cfg.cryptoEngine(ctx, r)
			if err != nil {
				return err
			}
			if !eng.CanEncrypt() {
				return cryptoErr("no recipients configured in [secrets]")
			}
			src, err := cfg.resolveFileArg(ctx, args[0])
			if err != nil {
				return err
			}
			plain, err := cfg.fsys.ReadFile(ctx, src)
			if err != nil {
				return err
			}
			cipher, err := eng.EncryptBytes(ctx, plain)
			if err != nil {
				return cryptoErr("%v", err)
			}
			var dst path.AbsPath
			if outFile != "" {
				if dst, err = cfg.resolveFileArg(ctx, outFile); err != nil {
					return err
				}
			} else {
				dst = path.AbsPath(src.String() + ".age")
			}
			if err := cfg.fsys.WriteFile(ctx, dst, cipher, fs.WriteOptions{Mode: 0o600, Overwrite: false}); err != nil {
				if os.IsExist(err) {
					return cryptoErr("%s already exists", dst)
				}
				return err
			}
			cfg.successf("encrypted %s -> %s", src, dst)
			return nil
		},
	}
	encrypt.Flags().StringVar(&outFile, "out", "", "output path (default: <file>.age)")

	decrypt := &cobra.Command{
		Use:   "decrypt <file.age>",
		Short: "Decrypt a file to stdout",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r, err := cfg.resolveManifest(ctx)
			if err != nil {
				return err
			}
			eng, _, err := cfg.cryptoEngine(ctx, r)
			if err != nil {
				return err
			}
			src, err := cfg.resolveFileArg(ctx, args[0])
			if err != nil {
				return err
			}
			cipher, err := cfg.fsys.ReadFile(ctx, src)
			if err != nil {
				return err
			}
			plain, err := eng.DecryptBytes(ctx, cipher)
			if err != nil {
				return cryptoErr("%v", err)
			}
			defer func() {
				for i := range plain {
					plain[i] = 0
				}
			}()
			_, err = cfg.Out.Write(plain)
			return err
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List secret names in the vault",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r, err := cfg.resolveManifest(ctx)
			if err != nil {
				return err
			}
			_, vault, err := cfg.cryptoEngine(ctx, r)
			if err != nil {
				return err
			}
			if vault == nil {
				cfg.infof("no vault configured")
				return nil
			}
			names := vault.Names()
			if cfg.JSON {
				return cfg.printJSON(names)
			}
			for _, n := range names {
				cfg.printf("%s\n", n)
			}
			return nil
		},
	}

	var value, valueFile string
	var fromStdin bool
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or update a secret in the vault",
		Long: "Add or update a secret in the vault.\n" +
			"Read the value from stdin (--stdin) or a file (--value-file) so it does\n" +
			"not appear in the process list or shell history; --value is kept for\n" +
			"compatibility but leaks the secret to other processes and history.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			r, err := cfg.resolveManifest(ctx)
			if err != nil {
				return err
			}
			eng, vault, err := cfg.cryptoEngine(ctx, r)
			if err != nil {
				return err
			}
			if vault == nil {
				return cryptoErr("no [secrets].vault configured")
			}
			if !eng.CanEncrypt() {
				return cryptoErr("no recipients configured")
			}
			secretValue, err := readSecretValue(ctx, cfg, value, valueFile, fromStdin)
			if err != nil {
				return err
			}
			vault.Set(args[0], secretValue)
			vp, err := cfg.resolveRepoRelative(ctx, r.Secrets.Vault)
			if err != nil {
				return cryptoErr("%v", err)
			}
			if err := crypto.SaveVault(ctx, cfg.fsys, vp, eng, vault); err != nil {
				return cryptoErr("%v", err)
			}
			cfg.successf("stored %s in %s", args[0], vp)
			return nil
		},
	}
	add.Flags().StringVar(&value, "value", "", "secret value (WARNING: visible in the process list and shell history; prefer --stdin or --value-file)")
	add.Flags().StringVar(&valueFile, "value-file", "", "read the secret value from this file")
	add.Flags().BoolVar(&fromStdin, "stdin", false, "read the secret value from stdin")

	cmd.AddCommand(keygen, encrypt, decrypt, list, add, newSecretRekeyCmd(cfg))
	return cmd
}

// readSecretValue returns the secret from exactly one of the supported
// sources, trimming a trailing newline so pipe and file input stay clean.
func readSecretValue(ctx context.Context, cfg *Config, value, valueFile string, fromStdin bool) (string, error) {
	sources := 0
	for _, used := range []bool{value != "", valueFile != "", fromStdin} {
		if used {
			sources++
		}
	}
	if sources == 0 {
		return "", cryptoErr("no secret value given (use --stdin, --value-file, or the insecure --value)")
	}
	if sources > 1 {
		return "", cryptoErr("give only one of --value, --value-file, and --stdin")
	}
	if valueFile != "" {
		home, err := cfg.homeDir(ctx)
		if err != nil {
			return "", cryptoErr("cannot resolve --value-file %s: %v", valueFile, err)
		}
		vp, err := resolveAddPath(valueFile, home)
		if err != nil {
			return "", cryptoErr("resolve --value-file %s: %v", valueFile, err)
		}
		data, err := os.ReadFile(vp.Native())
		if err != nil {
			return "", cryptoErr("read --value-file %s: %v", valueFile, err)
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	}
	if fromStdin {
		in := cfg.In
		if in == nil {
			in = os.Stdin
		}
		data, err := io.ReadAll(io.LimitReader(in, 1<<20))
		if err != nil {
			return "", cryptoErr("read secret from stdin: %v", err)
		}
		if len(data) == 0 {
			return "", cryptoErr("stdin was empty; the secret was not stored")
		}
		if len(data) == 1<<20 {
			return "", cryptoErr("secret on stdin is larger than 1 MiB")
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	}
	if value == "" {
		return "", cryptoErr("the secret value is empty; nothing was stored")
	}
	_, _ = fmt.Fprintln(cfg.Err, "warning: --value exposes the secret in the process list and shell history; use --stdin or --value-file next time")
	return value, nil
}

// resolveFileArg resolves a CLI file argument, preferring the repo.
func (c *Config) resolveFileArg(ctx context.Context, arg string) (path.AbsPath, error) {
	return c.resolveRepoRelative(ctx, arg)
}
