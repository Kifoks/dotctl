package cli

import (
	"context"
	"os"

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
	keygen := &cobra.Command{
		Use:   "keygen",
		Short: "Generate an age keypair",
		RunE: func(cmd *cobra.Command, args []string) error {
			key, err := crypto.GenerateKey()
			if err != nil {
				return cryptoErr("%v", err)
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
			dst := src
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

	var value string
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or update a secret in the vault",
		Args:  cobra.ExactArgs(1),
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
			if value == "" {
				return cryptoErr("--value is required (dotctl never prompts for secret values)")
			}
			vault.Set(args[0], value)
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
	add.Flags().StringVar(&value, "value", "", "secret value")

	cmd.AddCommand(keygen, encrypt, decrypt, list, add, newSecretRekeyCmd(cfg))
	return cmd
}

// resolveFileArg resolves a CLI file argument, preferring the repo.
func (c *Config) resolveFileArg(ctx context.Context, arg string) (path.AbsPath, error) {
	return c.resolveRepoRelative(ctx, arg)
}
