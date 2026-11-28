package cli

import (
	"context"
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/dotctl/dotctl/internal/crypto"
	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
)

func newDoctorCmd(cfg *Config) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose the environment and configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p := cfg.platform()
			cfg.printf("dotctl doctor\n\n")
			cfg.printf("os:            %s/%s\n", p.OS(), p.Arch())
			cfg.printf("shell:         %s\n", primaryShell(p, ctx))
			if home, err := p.Home(ctx); err == nil {
				cfg.printf("home:          %s\n", home)
			}
			if cfgDir, err := p.ConfigDir(ctx); err == nil {
				cfg.printf("config dir:    %s\n", cfgDir)
			}
			if stateDir, err := p.StateDir(ctx); err == nil {
				cfg.printf("state dir:     %s\n", stateDir)
			}
			if distro, err := p.DetectDistro(ctx); err == nil && p.OS() == "linux" {
				cfg.printf("distro:        %s (family %s, wsl=%v)\n", distro.ID, distro.Family, distro.WSL)
			}

			caps, err := p.Caps(ctx)
			if err != nil {
				cfg.warn("capabilities: %v", err)
			} else {
				cfg.printf("\ncapabilities\n")
				symlinkNote := ""
				if !caps.Symlink && p.OS() == "windows" {
					symlinkNote = "  (enable Developer Mode, or use link = \"copy\")"
				}
				cfg.printf("  symlinks:       %v%s\n", caps.Symlink, symlinkNote)
				cfg.printf("  junctions:      %v\n", caps.Junction)
				cfg.printf("  hard links:     %v\n", caps.Hardlink)
				cfg.printf("  admin/root:     %v\n", caps.Admin)
				cfg.printf("  developer mode: %v\n", caps.DeveloperMode)
				cfg.printf("  long paths:     %v (max %d)\n", caps.LongPaths, caps.MaxPathLen)
				if caps.MaxPathLen == 260 {
					cfg.warn("long path support is off; paths over 260 characters will fail")
				}
			}

			cfg.printf("\npackage managers\n")
			reg := cfg.registry(ctx)
			names := append([]string(nil), pkgmgr.KnownManagers()...)
			sort.Strings(names)
			for _, name := range names {
				m, ok := reg.Get(name)
				if !ok {
					continue
				}
				rep := m.Probe(ctx)
				cfg.printf("  %-8s %-14s %s\n", name, rep.State, rep.Version)
				if rep.State != pkgmgr.Available && rep.Remediation != "" {
					cfg.printf("           hint: %s\n", rep.Remediation)
				}
			}

			cfg.printf("\nmanifest\n")
			if m, err := cfg.loadManifest(ctx); err != nil {
				cfg.printf("  not available: %v\n", err)
			} else {
				cfg.printf("  valid: %d dotfiles, %d profiles\n", len(m.Dotfiles), len(m.Profiles))
				checkIdentityFile(ctx, cfg, m)
			}

			cfg.printf("\nstate\n")
			if dir, err := cfg.stateDir(ctx); err == nil {
				statePath := dir.Join("state.json")
				if ok, _ := fs.Exists(ctx, cfg.realFSOr(), statePath); ok {
					info, _ := cfg.realFSOr().Lstat(ctx, statePath)
					cfg.printf("  %s (mode %04o)\n", statePath, uint32(info.Mode.Perm()))
				} else {
					cfg.printf("  no state yet (%s)\n", statePath)
				}
			}
			return nil
		},
	}
}

func checkIdentityFile(ctx context.Context, cfg *Config, m *manifest.Manifest) {
	if m.Secrets == nil {
		return
	}
	if m.Secrets.Passphrase {
		cfg.printf("  secrets: passphrase mode (set %s)\n", crypto.EnvPassword)
		return
	}
	if m.Secrets.IdentityFile == "" {
		return
	}
	home, err := cfg.homeDir(ctx)
	if err != nil {
		return
	}
	abs, err := path.Expand(path.ExtPath(m.Secrets.IdentityFile), path.Env{Home: home.Native(), Lookup: os.LookupEnv})
	if err != nil {
		cfg.warn("identity file: %v", err)
		return
	}
	info, err := cfg.realFSOr().Lstat(ctx, abs)
	if err != nil {
		cfg.printf("  identity:      %s (missing)\n", abs)
		return
	}
	if info.Mode&0o077 != 0 {
		cfg.warn("identity file %s has mode %04o; use 0600", abs, info.Mode)
	} else {
		cfg.printf("  identity:      %s (0600 ok)\n", abs)
	}
}
