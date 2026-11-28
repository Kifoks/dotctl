# dotctl

Declarative dotfiles and system packages for **Linux and Windows** (amd64 and
arm64), in one static binary. dotctl replaces the chezmoi + GNU Stow combo with
automatic discovery, a reviewable manifest, age-encrypted secrets, and a
dry-run that shows real diffs.

- `dotctl scan` finds shell, git, editor, SSH, and Windows Terminal configs plus
  installed package managers (apt, cargo, npm, winget, scoop, choco) and writes
  a `manifest.toml`.
- `dotctl apply` converges the machine: templates rendered, secrets decrypted,
  backups taken, packages installed, everything idempotent.
- `dotctl apply --dry-run` prints a unified diff and touches nothing.
- Secrets live in the public repo only as age ciphertext (X25519 or a
  passphrase).
- macOS, Homebrew, and 32-bit targets are not supported, by design.

## Build

Requires Go 1.26+.

```sh
make build          # .dist/dotctl (host)
make test           # unit tests
make cross          # linux/windows x amd64/arm64
```

Or directly:

```sh
CGO_ENABLED=0 go build -o dotctl ./cmd/dotctl
```

## Quick start

```sh
mkdir ~/dotfiles && cd ~/dotfiles
dotctl init                 # manifest.toml, .gitignore, age key
dotctl scan --review        # see what would be adopted
dotctl scan --write         # write the merged manifest
# copy the detected files into the repo under the proposed source paths
dotctl apply --dry-run
dotctl apply --yes
```

Minimal manifest:

```toml
schema = 1
default_profile = "personal"

[settings]
link_strategy = "copy"      # symlink | hardlink | copy | auto

[[dotfiles]]
id = "gitconfig"
source = "git/gitconfig.tmpl"
target = "${HOME}/.gitconfig"
templated = true

[packages.apt]
packages = ["git", "ripgrep"]

[packages.winget]
packages = ["Git.Git", "Microsoft.VisualStudioCode"]

[profiles.work]
extends = "personal"
variables = { email = "me@corp.example" }
```

`[packages.apt]` on Windows (or `[packages.winget]` on Linux) is not an error: the
adapter reports `unsupported-os` and the entry is skipped with a warning.

## Commands

| Command | Purpose |
| --- | --- |
| `init` | Repo skeleton, `.gitignore`, age identity |
| `scan` | Detect configs and package managers; `--write`/`--review`/`--json` |
| `apply` | Converge: files, templates, secrets, packages |
| `apply --dry-run` / `diff` | Diff preview, no writes |
| `status` | Drift report (`--json`) |
| `manifest fmt` / `validate` | Canonical form, schema check |
| `secret keygen/encrypt/decrypt/list/add` | age key and vault management |
| `profile list/use` | Profile inspection and default switch |
| `backup list/restore/prune` | Content-addressed snapshots |
| `doctor` | Capabilities, package managers, key permissions, long paths |

Exit codes: `0` ok, `1` failure, `2` usage/manifest, `3` drift conflict,
`4` partial package failure, `5` secret/key error, `6` unsupported OS.

## Secrets

```toml
[secrets]
identity_file = "${HOME}/.config/dotctl/age.key"   # or ${APPDATA}/dotctl/age.key
vault = "secrets/vault.age"
recipients = ["age1..."]                            # public key only
```

- Whole files: name the source `*.age` and set `encrypted = true`.
- Vault: `dotctl secret add github_token --value ...`, then use
  `{{ secret "github_token" }}` in a template.
- Passphrase mode: `passphrase = true` and `DOTCTL_AGE_PASSWORD` in the
  environment; there is no prompt yet (deliberate: scripts and CI stay
  non-interactive).
- The identity file, `*.age.key`, and plaintext vault variants are in the
  generated `.gitignore`. Identity files must be mode `0600` on Linux (Windows
  inherits the profile ACL; Go cannot report POSIX bits there).
- Plaintext backups of secret-derived targets are off unless
  `settings.backup_secret_targets = true`.

## Platform notes

- **Links.** `auto` picks symlink on Linux; on Windows it copies files and uses
  a junction for directory trees (junctions need no elevation). Symlinks are
  used only if the unprivileged probe succeeds (Developer Mode). `doctor`
  reports every capability.
- **Paths.** Internally normalized to `C:/Users/me/...`; `\\?\` prefixing kicks
  in past 240 characters. `longPathAware` in the executable manifest is a
  release-build step.
- **Shells scanned.** Linux: `.bashrc`, `.bash_profile`, `.profile`,
  `.bash_aliases`, `.zshrc`, `.zprofile`, `.zshenv`, fish, `inputrc`, tmux,
  starship. Windows: PowerShell 7 / Windows PowerShell profiles (Documents
  known folder), Git Bash profiles, `.wslconfig`, Windows Terminal settings.
  WSL distro files are detected but never applied.
- **Editors.** VS Code / Insiders / Cursor / VSCodium under `~/.config/...`
  (Linux) or `%APPDATA%\...` (Windows); Neovim, Vim, JetBrains, Sublime, Zed.

## Repository layout

```
cmd/dotctl            entry point
internal/cli          commands and wiring
internal/manifest     schema, validation, profile/OS resolution
internal/path         typed paths, expansion, per-OS comparison keys
internal/fs           FS interface, RealFS, DryRunFS decorator, memfs
internal/platform     OS abstraction, shell/editor/SSH discovery
internal/scan         detectors and manifest merge
internal/apply        plan, diff, apply, backups, state, link strategies
internal/crypto       age engine, keyring, vault
internal/template     deterministic text/template engine
internal/pkgmgr       adapter interface + apt/cargo/npm/winget/scoop/choco
```

See [ARCHITECTURE.md](ARCHITECTURE.md) for the design and
[STATUS.md](STATUS.md) for what is implemented and what is still missing.

## Security

dotctl protects secrets at rest in a public repo. It does not protect against a
compromised machine, keyloggers, or memory inspection. `doctor` checks key
permissions; `gitleaks` belongs in your CI. Never commit an identity file.

