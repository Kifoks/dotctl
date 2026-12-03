// Package cli wires dotctl's commands together. It contains no domain logic:
// everything is delegated to the packages under internal/.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"

	"filippo.io/age"
	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/pkgmgr/registry"
	"github.com/dotctl/dotctl/internal/platform"
	"github.com/dotctl/dotctl/internal/template"
	"github.com/dotctl/dotctl/internal/tui"
)

// ExitError carries a specific process exit code.
type ExitError struct {
	Code int
	Err  error
}

// Error implements error.
func (e *ExitError) Error() string { return e.Err.Error() }

// Unwrap supports errors.Is/As.
func (e *ExitError) Unwrap() error { return e.Err }

func exitErr(code int, format string, args ...any) error {
	return &ExitError{Code: code, Err: fmt.Errorf(format, args...)}
}

// Config is the shared runtime state for all commands.
type Config struct {
	// Flags.
	RepoFlag     string
	ManifestFlag string
	Profile      string
	DryRun       bool
	Yes          bool
	JSON         bool
	Verbose      int
	Quiet        bool
	Offline      bool
	Force        bool
	AllowScripts bool
	StateDirFlag string
	Vars         map[string]string
	NoColor      bool

	// IO.
	Out io.Writer
	Err io.Writer
	In  io.Reader

	// PasswordPrompt replaces the interactive master-password prompt. It is
	// for tests; the CLI leaves it nil and uses crypto.ReadPassword.
	PasswordPrompt func() (string, error)
	// CredStore overrides the OS keyring backend (tests).
	CredStore crypto.CredStore
	// DisableKeyring skips the OS keyring even when one is available.
	DisableKeyring bool
	// Editor, when non-nil, replaces launching $VISUAL/$EDITOR (tests).
	Editor func(path string) error

	// Lazily initialised.
	realFS   fs.FS
	fsys     fs.FS
	plat     platform.Platform
	home     path.AbsPath
	repo     path.AbsPath
	manifest *manifest.Manifest
	log      *slog.Logger
	view     *tui.UI
	cmdName  string
	password string
}

// NewRoot builds the command tree.
func NewRoot(cfg *Config) *cobra.Command {
	root := &cobra.Command{
		Use:           "dotctl",
		Short:         "Declarative dotfiles and packages for Linux and Windows",
		Long:          "dotctl manages dotfiles and system packages from a single manifest.\nSecrets are encrypted with age. Linux and Windows only.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return cfg.setup(cmd)
		},
	}
	pf := root.PersistentFlags()
	pf.StringVar(&cfg.RepoFlag, "repo", "", "repository directory (default: search upwards for manifest.toml)")
	pf.StringVar(&cfg.ManifestFlag, "manifest", "", "manifest path (default: <repo>/manifest.toml)")
	pf.StringVar(&cfg.Profile, "profile", "", "profile to use (default: manifest default_profile)")
	pf.BoolVar(&cfg.DryRun, "dry-run", false, "show what would change without changing anything")
	pf.BoolVarP(&cfg.Yes, "yes", "y", false, "assume yes; do not prompt")
	pf.BoolVar(&cfg.JSON, "json", false, "machine-readable output")
	pf.CountVarP(&cfg.Verbose, "verbose", "v", "increase logging verbosity (twice: show underlying errors, three times: stack trace)")
	pf.BoolVarP(&cfg.Quiet, "quiet", "q", false, "only print warnings and errors")
	pf.BoolVar(&cfg.NoColor, "no-color", false, "disable colors and decorative output (also honours NO_COLOR)")
	pf.BoolVar(&cfg.Offline, "offline", false, "do not run package manager commands")
	pf.BoolVar(&cfg.Force, "force", false, "overwrite third-party changes to managed files")
	pf.BoolVar(&cfg.AllowScripts, "allow-scripts", false, "allow [[scripts]] to run")
	pf.StringVar(&cfg.StateDirFlag, "state-dir", "", "override the state directory")
	pf.StringToStringVar(&cfg.Vars, "var", nil, "template variable override (key=value)")
	root.SetOut(cfg.Out)
	root.SetErr(cfg.Err)
	_ = root.RegisterFlagCompletionFunc("profile", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		cfg.ensureRuntime()
		m, err := cfg.loadManifest(cmd.Context())
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		names := make([]string, 0, len(m.Profiles))
		for name := range m.Profiles {
			if strings.HasPrefix(name, toComplete) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		return names, cobra.ShellCompDirectiveNoFileComp
	})

	root.AddCommand(
		newVersionCmd(cfg),
		newInitCmd(cfg),
		newScanCmd(cfg),
		newAddCmd(cfg),
		newEditCmd(cfg),
		newApplyCmd(cfg),
		newDiffCmd(cfg),
		newStatusCmd(cfg),
		newManifestCmd(cfg),
		newSecretCmd(cfg),
		newProfileCmd(cfg),
		newBackupCmd(cfg),
		newDoctorCmd(cfg),
		newValidateCmd(cfg),
		newCompletionCmd(root, cfg),
	)
	return root
}

// entryIDCompletion completes --only from the resolved manifest. Manifest
// problems simply disable completion; they must never print to the shell.
func entryIDCompletion(cfg *Config) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		cfg.ensureRuntime()
		r, err := cfg.resolveManifest(cmd.Context())
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ids := make([]string, 0, len(r.Entries))
		for _, e := range r.Entries {
			if strings.HasPrefix(e.ID, toComplete) {
				ids = append(ids, e.ID)
			}
		}
		sort.Strings(ids)
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}

// Execute runs dotctl and returns a process exit code.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	cfg := &Config{Out: stdout, Err: stderr, In: stdin, Vars: map[string]string{}}
	root := NewRoot(cfg)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		cfg.printTopError(stderr, ee.Err)
		return ee.Code
	}
	cfg.printTopError(stderr, err)
	return 1
}

// printTopError renders a command failure in dotctl's error style:
// "dotctl: <command>: <what>: <why> (hint: <next step>)".
func (c *Config) printTopError(w io.Writer, err error) {
	prefix := "dotctl:"
	msg := userError(err)
	if c.cmdName != "" {
		prefix = "dotctl: " + c.cmdName + ":"
		// Command code sometimes prefixes its own name; do not say it twice.
		msg = strings.TrimPrefix(msg, c.cmdName+": ")
	}
	msg = prefix + " " + msg
	u := tui.New(w, w, nil, c.NoColor || c.JSON)
	if u.Plain() {
		_, _ = fmt.Fprintln(w, msg)
	} else {
		_, _ = fmt.Fprintf(w, "%s %s\n", u.Styles.Paint(tui.KindError, tui.IconError), u.Styles.Red(msg))
	}
	if c.Verbose >= 2 {
		_, _ = fmt.Fprint(w, verboseError(err))
	}
	if c.Verbose >= 3 {
		_, _ = fmt.Fprint(w, stackTrace())
	}
}

// ensureRuntime builds the filesystem and platform lazily. Shell completion
// callbacks may run without PersistentPreRun, so they cannot assume setup ran.
func (c *Config) ensureRuntime() {
	if c.fsys == nil {
		c.realFS = fs.NewReal()
		c.fsys = c.realFS
		if c.DryRun {
			c.fsys = fs.NewDryRunFS(c.realFS)
		}
	}
	if c.plat == nil {
		c.plat = platform.New(c.realFSOr())
	}
	if c.Vars == nil {
		c.Vars = map[string]string{}
	}
}

func (c *Config) setup(cmd *cobra.Command) error {
	c.cmdName = strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "dotctl"))
	c.ensureRuntime()
	level := slog.LevelWarn
	switch {
	case c.Verbose >= 2:
		level = slog.LevelDebug
	case c.Verbose == 1:
		level = slog.LevelInfo
	case c.Quiet:
		level = slog.LevelError
	}
	c.log = slog.New(slog.NewTextHandler(c.Err, &slog.HandlerOptions{Level: level}))
	return nil
}

func (c *Config) platform() platform.Platform {
	if c.plat == nil {
		c.plat = platform.New(c.realFSOr())
	}
	return c.plat
}

func (c *Config) realFSOr() fs.FS {
	if c.realFS != nil {
		return c.realFS
	}
	return fs.NewReal()
}

func (c *Config) homeDir(ctx context.Context) (path.AbsPath, error) {
	if c.home != "" {
		return c.home, nil
	}
	h, err := c.platform().Home(ctx)
	if err != nil {
		return "", err
	}
	c.home = h
	return h, nil
}

// resolveRepo locates the repository and loads the manifest.
func (c *Config) resolveRepo(ctx context.Context) error {
	if c.repo != "" {
		return nil
	}
	home, err := c.homeDir(ctx)
	if err != nil {
		return err
	}
	if c.RepoFlag != "" {
		abs, err := path.Expand(path.ExtPath(c.RepoFlag), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return err
		}
		c.repo = abs
		return nil
	}
	start := home
	if cwd, err := os.Getwd(); err == nil {
		if abs, err := path.Expand(path.ExtPath(cwd), path.Env{Home: home.Native(), Lookup: os.LookupEnv}); err == nil {
			start = abs
		}
	}
	root, err := manifest.FindRoot(ctx, c.fsys, start)
	if err != nil {
		return hint(exitErr(2, "%v", err),
			"run `dotctl init` in the repository, or pass --repo PATH")
	}
	c.repo = root
	return nil
}

func (c *Config) manifestPath(ctx context.Context) (path.AbsPath, error) {
	if err := c.resolveRepo(ctx); err != nil {
		return "", err
	}
	if c.ManifestFlag != "" {
		home, err := c.homeDir(ctx)
		if err != nil {
			return "", err
		}
		return path.Expand(path.ExtPath(c.ManifestFlag), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	}
	return manifest.DefaultPath(c.repo), nil
}

func (c *Config) loadManifest(ctx context.Context) (*manifest.Manifest, error) {
	if c.manifest != nil {
		return c.manifest, nil
	}
	p, err := c.manifestPath(ctx)
	if err != nil {
		return nil, err
	}
	m, err := manifest.Load(ctx, c.fsys, p)
	if err != nil {
		return nil, hint(exitErr(2, "%v", err),
			"fix the manifest, then run `dotctl validate` to see every problem at once")
	}
	c.manifest = m
	return m, nil
}

func (c *Config) resolveManifest(ctx context.Context) (*manifest.Resolved, error) {
	m, err := c.loadManifest(ctx)
	if err != nil {
		return nil, err
	}
	home, err := c.homeDir(ctx)
	if err != nil {
		return nil, err
	}
	r, err := manifest.Resolve(m, manifest.ResolveOptions{
		Profile: c.Profile,
		OS:      string(c.platform().OS()),
		Home:    home,
		Lookup:  os.LookupEnv,
		Vars:    c.Vars,
	})
	if err != nil {
		return nil, hint(exitErr(2, "%v", err),
			"run `dotctl validate`, or select another profile with --profile")
	}
	return r, nil
}

func (c *Config) stateDir(ctx context.Context) (path.AbsPath, error) {
	if c.StateDirFlag != "" {
		home, err := c.homeDir(ctx)
		if err != nil {
			return "", err
		}
		return path.Expand(path.ExtPath(c.StateDirFlag), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	}
	m := c.manifest
	if m != nil && m.Paths != nil && m.Paths.StateDir != "" {
		home, err := c.homeDir(ctx)
		if err != nil {
			return "", err
		}
		abs, err := path.Expand(path.ExtPath(m.Paths.StateDir), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	return c.platform().StateDir(ctx)
}

// registry builds the package manager registry for this OS.
func (c *Config) registry(ctx context.Context) pkgmgr.Registry {
	distro, _ := c.platform().DetectDistro(ctx)
	return registry.New(pkgmgr.RealExec{}, distro)
}

// engine builds the apply engine with secrets and templates wired in.
func (c *Config) engine(ctx context.Context, r *manifest.Resolved, needSecrets bool) (*apply.Engine, *crypto.Vault, error) {
	home, err := c.homeDir(ctx)
	if err != nil {
		return nil, nil, err
	}
	caps, err := c.platform().Caps(ctx)
	if err != nil {
		return nil, nil, err
	}
	distro, _ := c.platform().DetectDistro(ctx)

	eng := &apply.Engine{
		FS:       c.fsys,
		Repo:     c.repo,
		Home:     home,
		OS:       string(c.platform().OS()),
		Arch:     string(c.platform().Arch()),
		Host:     c.platform().Hostname(),
		User:     c.platform().User(),
		Shell:    primaryShell(c.platform(), ctx),
		IsWSL:    distro.WSL,
		Profile:  r.Profile,
		Caps:     caps,
		Log:      c.log,
		Env:      os.Getenv,
		Renderer: template.New(template.Options{}),
	}

	var vault *crypto.Vault
	if needSecrets && (r.Secrets.Recipients != nil || r.Secrets.Passphrase || r.Secrets.Vault != "") {
		engine, v, err := c.cryptoEngine(ctx, r)
		if err != nil {
			return nil, nil, err
		}
		eng.Crypto = engine
		vault = v
		if vault != nil {
			eng.Vault = secretLookup(vault, r.Secrets.Refs)
		}
	}
	return eng, vault, nil
}

func primaryShell(p platform.Platform, ctx context.Context) string {
	configs, err := p.ShellConfigs(ctx)
	if err != nil {
		return ""
	}
	for _, c := range configs {
		if strings.Contains(c.Detected, "primary") {
			return c.Shell
		}
	}
	return ""
}

func secretLookup(v *crypto.Vault, refs []manifest.SecretRef) func(string) (string, error) {
	return func(name string) (string, error) {
		key := name
		for _, r := range refs {
			if r.Name == name {
				if r.Key != "" {
					key = r.Key
				}
				break
			}
		}
		value, ok := v.Get(key)
		if !ok {
			return "", fmt.Errorf("secret %q not found in vault", name)
		}
		return value, nil
	}
}

// credStore returns the configured OS keyring backend, or nil when the
// platform has none or it has been disabled.
func (c *Config) credStore() crypto.CredStore {
	if c.DisableKeyring {
		return nil
	}
	if c.CredStore != nil {
		return c.CredStore
	}
	return crypto.DefaultCredStore()
}

// masterPassword resolves the master passphrase: DOTCTL_AGE_PASSWORD first,
// then an injected prompt, then a terminal prompt. The result is cached for
// the rest of the process so a command never asks twice.
func (c *Config) masterPassword() (string, error) {
	if c.password != "" {
		return c.password, nil
	}
	if p := os.Getenv(crypto.EnvPassword); p != "" {
		c.password = p
		return p, nil
	}
	var (
		p   string
		err error
	)
	if c.PasswordPrompt != nil {
		p, err = c.PasswordPrompt()
	} else {
		in := c.In
		if in == nil {
			in = os.Stdin
		}
		p, err = crypto.ReadPassword(in, c.Err, "Master password: ")
	}
	if err != nil {
		return "", hint(exitErr(5, "passphrase mode is enabled, but no password is available: %v", err),
			"set "+crypto.EnvPassword+" for non-interactive use")
	}
	c.password = p
	return p, nil
}

// cryptoEngine builds an age engine and loads the vault.
func (c *Config) cryptoEngine(ctx context.Context, r *manifest.Resolved) (crypto.Engine, *crypto.Vault, error) {
	home, err := c.homeDir(ctx)
	if err != nil {
		return nil, nil, err
	}
	env := path.Env{Home: home.Native(), Lookup: os.LookupEnv}
	password := os.Getenv(crypto.EnvPassword)

	var recipients []age.Recipient
	var identities []age.Identity
	if r.Secrets.Passphrase {
		if password == "" {
			password, err = c.masterPassword()
			if err != nil {
				return nil, nil, err
			}
		}
		rec, err := crypto.ScryptRecipient(password)
		if err != nil {
			return nil, nil, exitErr(5, "%v", err)
		}
		recipients = append(recipients, rec)
		id, err := age.NewScryptIdentity(password)
		if err != nil {
			return nil, nil, exitErr(5, "%v", err)
		}
		identities = append(identities, id)
	}

	kr := &crypto.Keyring{
		AllowInsecure:  false,
		Password:       password,
		CredStore:      c.CredStore,
		DisableKeyring: c.DisableKeyring,
	}
	if r.Secrets.IdentityFile != "" {
		abs, err := path.Expand(path.ExtPath(r.Secrets.IdentityFile), env)
		if err != nil {
			return nil, nil, exitErr(5, "secrets.identity_file: %v", err)
		}
		kr.IdentityFile = abs
	}
	ids, idErr := kr.Identities(ctx, c.fsys)
	if idErr == nil {
		identities = append(identities, ids...)
	} else if len(identities) == 0 {
		// Only fatal when decryption is actually required by the caller.
		c.log.Debug("no identities", "error", idErr)
	}

	if !r.Secrets.Passphrase {
		if len(r.Secrets.Recipients) == 0 {
			return nil, nil, exitErr(5, "[secrets]: no recipients configured")
		}
		recipients, err = crypto.ParseRecipients(r.Secrets.Recipients)
		if err != nil {
			return nil, nil, exitErr(5, "%v", err)
		}
	}

	engine := crypto.New(recipients, identities, true)
	var vault *crypto.Vault
	if r.Secrets.Vault != "" {
		if !engine.CanDecrypt() {
			return nil, nil, exitErr(5, "cannot decrypt vault %s: %v", r.Secrets.Vault, idErr)
		}
		p, err := c.resolveRepoRelative(ctx, r.Secrets.Vault)
		if err != nil {
			return nil, nil, exitErr(5, "secrets.vault: %v", err)
		}
		v, err := crypto.LoadVault(ctx, c.fsys, p, engine)
		if err != nil {
			return nil, nil, exitErr(5, "%v", err)
		}
		vault = v
	}
	return engine, vault, nil
}

// resolveRepoRelative resolves a path that may be absolute, home-relative, or
// relative to the repository root.
func (c *Config) resolveRepoRelative(ctx context.Context, raw string) (path.AbsPath, error) {
	home, err := c.homeDir(ctx)
	if err != nil {
		return "", err
	}
	abs, err := path.Expand(path.ExtPath(raw), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	if err == nil {
		return abs, nil
	}
	if errors.Is(err, path.ErrNotAbsolute) {
		rel := path.RelPath(strings.ReplaceAll(raw, `\`, "/"))
		if rel.Valid() {
			return c.repo.Join(rel), nil
		}
	}
	return "", err
}

// confirm asks a yes/no question unless --yes is set. Interactive terminals
// get a huh prompt; pipes and tests keep the line-based fallback.
func (c *Config) confirm(ctx context.Context, prompt string) bool {
	if c.Yes {
		return true
	}
	if c.In != nil {
		if ok, err := c.ui().Confirm(ctx, prompt, "Review the changes above before applying them."); err == nil {
			return ok
		} else if !errors.Is(err, tui.ErrNotInteractive) {
			c.warn("%v", err)
		}
	}
	_, _ = fmt.Fprintf(c.Out, "%s [y/N] ", prompt)
	reader := bufio.NewReader(c.In)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

// confirmFirstApply is the first-run prompt. Unlike confirm, an empty answer
// means yes: the user has just reviewed a complete preview and the documented
// prompt is "Y/n". The line-based fallback keeps pipes and tests working.
func (c *Config) confirmFirstApply(ctx context.Context, prompt string) bool {
	if c.Yes {
		return true
	}
	if c.In != nil {
		if ok, err := c.ui().Confirm(ctx, prompt, "First apply: review the preview above before writing."); err == nil {
			return ok
		} else if !errors.Is(err, tui.ErrNotInteractive) {
			c.warn("%v", err)
		}
	}
	_, _ = fmt.Fprintf(c.Out, "%s [Y/n] ", prompt)
	reader := bufio.NewReader(c.In)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		// EOF without an answer is not consent.
		return false
	}
	line = strings.ToLower(strings.TrimSpace(line))
	return line != "n" && line != "no"
}

func (c *Config) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.Out, format, args...)
}

func (c *Config) warn(format string, args ...any) {
	c.ui().Warn(format, args...)
}
