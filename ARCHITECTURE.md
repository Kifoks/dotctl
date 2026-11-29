# dotctl — Architecture

| Field | Value |
| --- | --- |
| Status | Draft, design frozen for M1 |
| Version | 1.0 |
| Target Go | 1.23+ (`CGO_ENABLED=0`) |
| Supported OS | Linux, Windows |
| Supported arch | `amd64`, `arm64` |
| Explicitly unsupported | macOS, FreeBSD, 32-bit targets |
| Manifest schema | `schema = 1` |

> **Implementation status:** see [STATUS.md](STATUS.md). This document is the
> design; STATUS.md records what is built, verified, and still missing.

`dotctl` is a single-binary CLI for declarative dotfile and package management. It
replaces the chezmoi + GNU Stow combination with automatic discovery
(`dotctl scan`), first-class Windows support, and built-in secret encryption.

This document is the single source of truth for the repository layout, the
manifest schema, the Go interfaces between subsystems, and the delivery plan. It
is written to be implemented from, not merely read.

---

## 1. Product Definition

### 1.1 Goals

1. **One binary, zero runtime dependencies.** No Python, no shell scripts, no
   external `git`/`age`/`gpg` process required for core operations. Everything is
   compiled into the binary; `CGO_ENABLED=0` so binaries are static and
   cross-compilable.
2. **Discover, don't hand-write.** `dotctl scan` walks well-known config
   locations, detects installed package managers, and emits a reviewable
   `manifest.toml`.
3. **Secrets safe in a public repo.** age encryption (X25519 + ChaCha20-Poly1305)
   with either a master password (scrypt recipient) or a local key file.
4. **Predictable, reversible changes.** `apply` is idempotent, backs up before
   overwrite, and `--dry-run` shows a real diff of what would change.
5. **Honest platform behaviour.** Linux and Windows are equal citizens; capability
   gaps (symlink privileges, missing package manager) are reported, not guessed.

### 1.2 Non-goals

- macOS support. No Homebrew adapter, no `darwin` release target, no Homebrew tap.
- Cross-machine sync/transport. `dotctl` operates on the local filesystem and a
  git-managed repo the user already owns.
- Full configuration management (idempotent service/daemon management). Out of
  scope; `run` scripts cover the escape hatch.
- GPG encryption. age only, plus age-native passphrase mode.
- GUI. CLI + `--json` output only.

### 1.3 Design principles

| Principle | Consequence |
| --- | --- |
| Source state → target state → actual state | Every operation is a pure plan plus a minimal set of writes. |
| Thin system abstraction | All OS access goes through `fs.FS` and `platform.Platform`; `--dry-run` is a decorator, not a code path. |
| Capability probing over OS guessing | Behaviour depends on what was detected at runtime, not on `runtime.GOOS` checks scattered in logic. |
| Machine-owned manifest, human-reviewed | `scan` merges, never silently clobbers; writes are explicit. |
| Fail soft on packages, fail hard on files | A missing `winget` degrades to a warning; a failed file write aborts the entry. |

### 1.4 CLI command surface

| Command | Purpose |
| --- | --- |
| `dotctl init` | Create repo skeleton, key material, initial manifest. |
| `dotctl scan [--write] [--json]` | Detect configs and package managers; emit/merge manifest. |
| `dotctl apply [--dry-run] [--profile P] [--only files\|packages]` | Converge machine to manifest. |
| `dotctl diff` | Alias of `apply --dry-run` with no prompt. |
| `dotctl validate` | Parse and validate the manifest without applying; reports all problems. |
| `dotctl status [--json]` | Drift report: managed entries out of sync, unknown files. |
| `dotctl add <path> [--encrypt] [--template]` | Adopt an existing file into the repo. |
| `dotctl edit <id>` | Edit source file, render preview, optional re-apply. |
| `dotctl secret keygen \| encrypt \| decrypt \| rekey \| list` | Key and secret lifecycle. |
| `dotctl profile list \| use <name>` | Profile inspection and default switch. |
| `dotctl backup list \| restore <id> \| prune` | Backup management. |
| `dotctl doctor` | Environment diagnostics (long paths, symlink rights, PM CLIs, key perms). |
| `dotctl manifest fmt \| validate` | Normalize and schema-check the manifest. |
| `dotctl completion <shell>` | Shell completion scripts. |

Global flags: `--repo`, `--manifest`, `--profile`, `--dry-run`, `--yes`,
`--json`, `--verbose`, `--no-color`, `--offline`.

### 1.5 Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success, or dry run with no pending changes |
| 1 | Generic failure |
| 2 | Usage / manifest validation error |
| 3 | Drift conflict (target modified by third party; `--force` required) |
| 4 | Partial package failure (files applied, some packages unavailable/failed) |
| 5 | Secret or key error (missing identity, wrong password, bad recipient) |
| 6 | Unsupported platform |

---

## 2. Platform Support Matrix

| Concern | Linux | Windows |
| --- | --- | --- |
| Primary config root | `$XDG_CONFIG_HOME` → `~/.config` | `%APPDATA%` (Roaming) |
| Local state | `$XDG_STATE_HOME` → `~/.local/state/dotctl` | `%LOCALAPPDATA%\dotctl` |
| Cache | `$XDG_CACHE_HOME` → `~/.cache/dotctl` | `%LOCALAPPDATA%\dotctl\cache` |
| Home | `$HOME` | `%USERPROFILE%` |
| Path separator | `/` | `\` (normalized internally to `/`) |
| File linking default | `symlink` | `copy` (symlink opt-in, hardlink second choice) |
| Shell configs | `.bashrc`, `.bash_profile`, `.profile`, `.zshrc`, `.zprofile`, `.config/fish/config.fish` | `$PROFILE` (CurrentUserAllHosts + CurrentUserCurrentHost), Windows Terminal `settings.json`, optional WSL configs |
| SSH | `~/.ssh` | `%USERPROFILE%\.ssh` |
| Editors | `~/.config/{Code,Cursor,nvim,vim}`, `~/.vimrc`, `~/.config/JetBrains` | `%APPDATA%\{Code,Cursor}`, `%USERPROFILE%\.vimrc`, `%LOCALAPPDATA%\nvim` |
| Package managers | apt, cargo, npm, pnpm, go | winget, scoop, cargo, npm; choco (stretch) |
| Privilege | apt via `sudo -n` detection | winget per-user, scoop per-user, choco requires admin |
| Path length limit | 4096 bytes | 260 chars legacy, 32767 with long-path support |
| Case sensitivity | Case-sensitive | Case-insensitive, case-preserving |

`runtime.GOOS == "darwin"` is never a supported branch. A binary running on any
other OS terminates with exit code 6 and a message naming the supported
platforms.

---

## 3. Technology Stack

| Concern | Choice | Rationale |
| --- | --- | --- |
| CLI framework | `github.com/spf13/cobra` + `pflag` | Composable subcommands, shell completion, mature. |
| TOML | `github.com/pelletier/go-toml/v2` | Fast, strict decoding, good error positions, Active TOML v1.0. |
| Encryption | `filippo.io/age` | Reference implementation of the age spec; X25519 + ChaCha20-Poly1305; scrypt recipients for passwords. |
| Templating | `text/template` (stdlib) + curated func map | No Sprig: smaller binary, no half-supported function surface, deterministic output. |
| Glob matching | `github.com/bmatcuk/doublestar/v4` | `**` globs plus Windows-aware path matching. |
| Locking | `github.com/gofrs/flock` | `flock`/`LockFileEx` behind one API, pure Go. |
| Logging | `log/slog` (stdlib) | Leveled, colorful when TTY, machine-readable with `--json`. |
| Assertions | `github.com/stretchr/testify` | Only in tests. |
| E2E scripts | `github.com/rogpeppe/go-internal/testscript` | Command-level golden tests, same pattern chezmoi uses. |
| Container tests | `github.com/testcontainers/testcontainers-go` | Linux integration matrices. |
| Release | `goreleaser` | Cross-compilation matrix, archives, checksums, signing. |

Dependency budget: direct dependencies stay under ~10. Anything heavier must be
justified in an ADR.

### 3.1 Binary hardening / metadata

- `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=true`,
  `-ldflags="-s -w -X main.version=… -X main.commit=… -X main.date=…"`.
- Windows executable embeds a manifest (`rsrc.syso` generated at build time)
  declaring `longPathAware` and `asInvoker` (no elevation request).
- Reproducible builds: `-trimpath`, deterministic archive ordering, no timestamp
  embedding beyond `main.date`.

---

## 4. Project Directory Structure

```
dotctl/
├── cmd/
│   └── dotctl/
│       ├── main.go                     # thin: build info, root command, exit code
│       ├── main_linux.go               # signal handling (SIGINT/SIGTERM), TTY detect
│       ├── main_windows.go             # console mode, Ctrl-C handling
│       └── rsrc_windows.syso           # generated: longPathAware + asInvoker manifest
├── internal/
│   ├── cli/
│   │   ├── root.go                     # Config struct, persistent flags, wiring
│   │   ├── apply.go  diff.go  status.go  scan.go
│   │   ├── add.go  edit.go  init.go  doctor.go
│   │   ├── secret.go  profile.go  backup.go  manifest.go
│   │   ├── output.go                   # human vs --json rendering, color, tables
│   │   └── errors.go                   # exit-code mapping
│   ├── manifest/
│   │   ├── schema.go                   # Go structs mirroring manifest.toml, schema=1
│   │   ├── load.go                     # decode + strict validation + defaults
│   │   ├── validate.go                 # cross-field invariants, path conflicts
│   │   ├── merge.go                    # scan candidate merge policy
│   │   ├── encode.go                   # deterministic TOML emitter (stable order)
│   │   └── resolve.go                  # profile + OS overlay resolution → Resolved
│   ├── path/
│   │   ├── path.go                     # AbsPath, RelPath, ExtPath types, Join, Clean
│   │   ├── expand.go                   # ~, ${HOME}, %USERPROFILE%, env expansion
│   │   ├── key_linux.go                # comparison key (case-sensitive)
│   │   └── key_windows.go              # comparison key (case-folded, volume-normalized)
│   ├── fs/
│   │   ├── fs.go                       # FS interface, FileInfo, WriteOptions
│   │   ├── real.go                     # RealFS: os.* + capability probes
│   │   ├── real_linux.go               # volume info, symlink probe, file modes
│   │   ├── real_windows.go             # \\?\ prefixing, junction support, ACL probe
│   │   ├── dryrun.go                   # DryRunFS decorator + recorder
│   │   ├── memfs/
│   │   │   └── memfs.go                # in-memory FS for unit tests
│   │   └── atomic.go                   # temp file + rename write helper
│   ├── platform/
│   │   ├── platform.go                 # Platform interface, OS/Arch enums
│   │   ├── linux.go                     # //go:build linux
│   │   ├── windows.go                   # //go:build windows
│   │   └── unsupported.go               # //go:build !linux && !windows
│   ├── discover/
│   │   ├── detector.go                 # Detector interface + registry
│   │   ├── git.go  shell_linux.go  shell_windows.go
│   │   ├── editor_linux.go  editor_windows.go
│   │   ├── ssh.go  terminal_windows.go  wsl_windows.go
│   │   └── packages.go                 # package-manager presence detection
│   ├── pkgmgr/
│   │   ├── manager.go                  # Manager interface, Spec, Availability
│   │   ├── registry/                   # per-OS registry assembly (build tags)
│   │   │   ├── registry.go
│   │   │   ├── registry_linux.go  registry_windows.go
│   │   ├── exec.go                     # runner interface (injectable for tests)
│   │   ├── apt/apt.go
│   │   ├── cargo/cargo.go
│   │   ├── npm/npm.go
│   │   ├── winget/winget.go
│   │   ├── scoop/scoop.go
│   │   └── choco/choco.go              # stretch goal
│   ├── crypto/
│   │   ├── engine.go                   # Engine interface (age)
│   │   ├── age.go                      # age implementation
│   │   ├── keyring.go                  # KeyProvider interface + resolution order
│   │   ├── filekey.go                  # age identity file (0600 / ACL checked)
│   │   ├── passphrase.go               # scrypt recipient + interactive prompt
│   │   ├── envkey.go                   # DOTCTL_AGE_KEY (CI escape hatch)
│   │   └── vault.go                    # secrets bundle (encrypted TOML)
│   ├── template/
│   │   ├── engine.go                   # Renderer interface, Data struct
│   │   ├── funcs.go                    # secret, env, default, isWindows, …
│   │   ├── partials.go                 # include/define from templates/
│   │   └── engine_test.go
│   ├── apply/
│   │   ├── plan.go                     # Entry → Action plan
│   │   ├── entry.go                    # manage/remove/link/copy/backup actions
│   │   ├── apply.go                    # executor, ordering, rollback on abort
│   │   ├── diff.go                     # unified diff, binary detection
│   │   ├── backup.go                   # content-addressed backups + snapshots
│   │   ├── state.go                    # state.json read/write, EntryState
│   │   ├── lock.go                     # single-writer lock
│   │   └── link/
│   │       ├── link.go                 # strategy selection + probe results
│   │       ├── link_linux.go           # symlink, hardlink
│   │       └── link_windows.go         # symlink (privilege), hardlink, junction, copy
│   ├── scan/
│   │   ├── scan.go                     # orchestrates detectors → candidates
│   │   ├── candidate.go                # Candidate model + confidence
│   │   └── write.go                    # merge + emit + backup of manifest
│   └── version/
│       └── version.go
├── pkg/
│   └── dotctl/
│       └── public.go                   # stable import surface for embedders/plugins
├── testdata/
│   ├── golden/
│   │   ├── manifest/*.golden.toml
│   │   ├── diff/*.golden.txt
│   │   └── scan/*.golden.json
│   ├── fixtures/
│   │   ├── home-linux/{.bashrc,.zshrc,.gitconfig,.ssh/config,.config/Code/User/settings.json}
│   │   └── home-windows/{Documents/WindowsPowerShell/Microsoft.PowerShell_profile.ps1,gitconfig,AppData/Roaming/Code/User/settings.json}
│   └── scripts/                        # testscript .txtar files
│       ├── scan_basic.txtar
│       ├── apply_dryrun.txtar
│       ├── apply_backup.txtar
│       └── secret_roundtrip.txtar
├── docs/
│   ├── ARCHITECTURE.md                 # this file
│   ├── manifest-reference.md
│   ├── platforms/windows.md
│   └── adr/0001-age-over-custom-aead.md
├── .github/workflows/
│   ├── ci.yml                          # lint, unit, testscript (linux + windows)
│   ├── integration.yml                 # testcontainers matrices
│   └── release.yml                     # goreleaser + signing + winget/scoop publish
├── .goreleaser.yaml
├── .golangci.yaml
├── go.mod  go.sum
├── Makefile
└── README.md
```

### 4.1 Package layout rules

- `cmd/dotctl` contains wiring only: parse flags, build `cli.Config`, call
  `Run`, translate errors to exit codes. No business logic.
- `internal/...` is private; `pkg/dotctl` exposes only stable types needed for
  embedding (`manifest.Manifest`, `crypto.Engine`, `pkgmgr.Manager`) and is
  versioned as an API surface.
- One package per concern; no package imports `internal/cli`. Dependency
  direction is strictly inward: `cli → apply/scan → manifest/crypto/template →
  fs/platform → path`.
- Build-tagged files are named `*_linux.go`, `*_windows.go`,
  `*_unsupported.go`; the non-tagged file declares the interface or the generic
  implementation. Every build-tagged pair must be exhaustively covered by a
  compile-time test job for both `GOOS` values (see §12).

---

## 5. Core Domain Model

Borrowed from chezmoi's proven decomposition ([chezmoi architecture](https://www.chezmoi.io/developer-guide/architecture/)),
with one addition (`Plan`) that makes dry-run and diff first-class rather than
side effects of logging.

```
manifest.toml
     │ resolve profiles + OS overlays
     ▼
  DesiredState  ──────────────┐
     │ (entries, packages)    │
     ▼                        │
  Planner ──► Plan ──► Differ ──► DiffSet (preview)
                │                 │
                ▼                 ▼
             Applier ──────► Backup ──► Writes ──► StateStore
                │                                    │
                └────────── FS (real | dry-run) ◄────┘
```

| Type | Meaning |
| --- | --- |
| `DesiredEntry` | One resolved dotfile: source blob, target path, mode, link strategy, render flags, origin (manifest or scan). |
| `Action` | `mkdir`, `write`, `copy`, `link`, `remove`, `noop`, `backup`. |
| `Plan` | Ordered `[]Action` plus per-entry `EntryPlan{Desired, Actual, Actions, Reason}`. |
| `DiffSet` | Rendered before/after pairs for text entries, plus `Binary`/`ModeOnly` markers. |
| `EntryState` | Persisted `{target, sha256, mode, kind, source_id, applied_at}` used to detect third-party drift. |

`apply` semantics, in order:

1. Load + resolve manifest (`profile` overlay, then OS overlay).
2. Read actual state of every target (`Lstat`, hash if regular file).
3. Compare: absent → `write`; identical bytes+mode+kind → `noop` (idempotency);
   differs and last-written hash matches actual → safe overwrite; differs and
   actual hash ≠ remembered hash → **drift**, requires `--force` or `--keep`/
   `--overwrite` choice (exit 3).
4. Emit plan. `--dry-run` stops here and prints the diff.
5. Confirm (unless `--yes`), back up, execute, verify by re-stat/re-hash.
6. Persist `EntryState` for successful entries only.

Ordering: directories before files before links before removals; package
installation after files; user `run` scripts last. Failures inside one entry
abort that entry only when `--strict`, otherwise aggregate and report.

---

## 6. `manifest.toml` Schema (schema = 1)

The manifest is the only declarative input. It lives at the repo root (default
`manifest.toml`), is committed, and contains **no plaintext secrets** — only
ciphertext paths, public recipients, and secret *names*.

### 6.1 Complete example

```toml
# dotctl manifest — schema 1
# Generated by `dotctl scan`, safe to edit by hand.
schema = 1
name = "kifoks-workstation"
default_profile = "personal"

[settings]
backup_keep     = 10          # number of snapshots retained by `backup prune`
link_strategy   = "auto"      # auto | symlink | hardlink | copy
on_conflict     = "abort"     # abort | keep | overwrite
package_timeout = "15m"
strict_packages = false       # true makes any package failure exit 4
newline         = "preserve"  # preserve | lf | crlf

[paths]
config_dir = ""               # empty = platform default
state_dir  = ""

[scan]
include            = ["git", "shell", "editor", "ssh", "terminal"]
ignore             = ["~/.ssh/*.pub", "~/.ssh/known_hosts", "**/*.log"]
extra_paths        = []
max_depth          = 3
include_private_keys = false  # false: ~/.ssh/id_* recorded but encrypted=true

# ── Secrets ──────────────────────────────────────────────────────────────
[secrets]
identity_file = "~/.config/dotctl/age.key"   # ignored by git
vault         = "secrets/vault.age"          # encrypted TOML bundle
recipients    = ["age1qk5…", "age1x2m…"]     # public keys only

[[secrets.refs]]
name        = "github_token"
key         = "github_token"                 # key inside the vault
description = "GitHub PAT for gh CLI"
required    = true

[[secrets.refs]]
name        = "wifi_psk"
key         = "wifi_psk"
required    = false

# ── Dotfiles ─────────────────────────────────────────────────────────────
[[dotfiles]]
id        = "gitconfig"
source    = "git/gitconfig.tmpl"
target    = "${HOME}/.gitconfig"
templated = true
encrypted = false
mode      = "0644"
link      = "symlink"          # symlink | hardlink | copy | auto
profiles  = ["personal", "work"]
tags      = ["git"]

[[dotfiles]]
id        = "ssh_config"
source    = "ssh/config.tmpl"
target    = "${HOME}/.ssh/config"
templated = true
mode      = "0600"
link      = "copy"
tags      = ["ssh"]

[[dotfiles]]
id        = "nvim"
source    = "nvim"
target    = "~/.config/nvim"
kind      = "tree"             # file | tree
link      = "symlink"
tags      = ["editor"]

[[dotfiles]]
id        = "npmrc"
source    = "secrets/npmrc.age"
target    = "${HOME}/.npmrc"
encrypted = true
mode      = "0600"
tags      = ["secrets"]

# ── Per-OS overrides (sub-tables of the preceding [[dotfiles]]) ──────────

[[dotfiles]]
id        = "powershell_profile"
source    = "windows/profile.ps1.tmpl"
target    = "${USERPROFILE}/Documents/PowerShell/Microsoft.PowerShell_profile.ps1"
templated = true
tags      = ["shell"]
  [dotfiles.windows]
  target = "${USERPROFILE}/Documents/PowerShell/Microsoft.PowerShell_profile.ps1"
  [dotfiles.linux]
  enabled = false

[[dotfiles]]
id        = "bashrc"
source    = "shell/bashrc.tmpl"
target    = "${HOME}/.bashrc"
templated = true
tags      = ["shell"]
  [dotfiles.linux]
  target  = "${HOME}/.bashrc"
  [dotfiles.windows]
  enabled = false

# ── Packages ─────────────────────────────────────────────────────────────
[packages.apt]
packages = ["git", "ripgrep", "build-essential", "neovim"]

[[packages.apt.specs]]
name     = "docker.io"
profiles = ["work"]

[[packages.apt.specs]]
name     = "neovim"
version  = "0.10.*"
optional = true

[packages.cargo]
packages = ["bat", "fd-find", "starship"]

[packages.npm]
packages = ["typescript", "pnpm"]

[packages.winget]
packages = ["Git.Git", "Microsoft.VisualStudioCode", "Microsoft.PowerShell", "JanDeDobbeleer.OhMyPosh"]

[[packages.winget.specs]]
name     = "Microsoft.VisualStudioCode"
optional = true

[packages.scoop]
packages = ["jq", "ripgrep"]

[[packages.scoop.specs]]
name     = "neovim"
optional = true

[packages.choco]              # stretch goal; skipped unless available
packages = []

# ── Profiles ─────────────────────────────────────────────────────────────
[profiles.personal]
description = "Home machines"
variables   = { email = "me@personal.example", editor = "nvim" }
exclude_tags = ["corp"]

[profiles.work]
description  = "Corporate laptop"
extends      = "personal"
variables    = { email = "me@corp.example", editor = "code" }
exclude_tags = ["gaming"]
strict_packages = true

  [profiles.work.packages]
  apt    = ["docker.io", "kubectl"]
  winget = ["Microsoft.VisualStudio.2022.Professional"]

  [profiles.work.dotfiles]
  exclude = ["nvim"]

# ── Hooks (optional, explicit allowlist) ─────────────────────────────────
[[scripts]]
id       = "reload-shell"
run      = "echo 'dotctl: applied'"
shell    = "auto"             # sh on linux, pwsh or powershell on windows
run_onchange = true
profiles = ["personal"]
```

### 6.2 Top-level fields

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `schema` | int | yes | Must equal `1`. Unknown greater values abort with a migration hint. |
| `name` | string | no | Informational machine/repo label. |
| `default_profile` | string | no | Defaults to `personal`. Must exist in `[profiles]`. |
| `settings` | table | no | Defaults below. |
| `paths` | table | no | Overrides for repo/state dirs; empty means platform default. |
| `scan` | table | no | Scan inclusion/ignore rules; written by `scan --write`. |
| `secrets` | table | no | Required only if any entry has `encrypted = true` or templates call `secret`. |
| `dotfiles` | array of tables | yes (may be empty) | See §6.3. |
| `packages` | table | no | Map of manager name → `{packages, specs}`. |
| `profiles` | table | no | Named overlays. |
| `scripts` | array of tables | no | Escape hatch; never run in dry-run. |

### 6.3 `[[dotfiles]]` fields

| Field | Type | Default | Notes |
| --- | --- | --- | --- |
| `id` | string | derived from `source` | Unique, stable, used by `--only`, state, and diffs. |
| `source` | string | required | Repo-relative path. `.age` suffix ⇒ encrypted; `.tmpl` suffix ⇒ templated (or explicit flags). |
| `target` | string | required | Accepts `~`, `${HOME}`, `${USERPROFILE}`, `${APPDATA}`, `${LOCALAPPDATA}`, `${XDG_CONFIG_HOME}`, and any `${ENV}`. |
| `kind` | `file` \| `tree` | `file` | `tree` manages a directory tree recursively. |
| `templated` | bool | inferred | Rendered with the profile/OS variable set. |
| `encrypted` | bool | inferred | Source is age ciphertext. |
| `mode` | string octal | `0644` (files), `0755` (trees) | Ignored on Windows except read-only bit. |
| `link` | `auto`\|`symlink`\|`hardlink`\|`copy` | `auto` | `auto` resolves per OS + capability probe (§8.3). |
| `profiles` | []string | all | Entry is skipped unless the active profile is listed. |
| `tags` | []string | empty | Used by profile includes/excludes and `--tag`. |
| `enabled` | bool | `true` | Per-OS tables typically set `false`. |
| `newline` | `preserve`\|`lf`\|`crlf` | inherit | Applied last, after templating. |
| `[dotfiles.linux]`, `[dotfiles.windows]` | table | — | Overlay of any field above; `target`, `source`, `mode`, `link`, `enabled` are the common cases. |
| `[dotfiles.windows.requires]` | table | — | `admin = true`, `dev_mode = true` gates capability-requiring entries. |

Overlay rule: the OS table is merged onto the base entry field-by-field, with
maps merged and scalars replaced. `enabled = false` in an OS table removes the
entry on that OS; it is not an error.

### 6.4 `[packages]` fields

Shape of one manager section (fields are uniform across adapters):

```toml
[packages.<manager>]
packages = ["name", …]      # unversioned, non-optional, all profiles

[[packages.<manager>.specs]]
name     = "neovim"
version  = "0.10.*"         # adapter-specific constraint; may be ignored with a warning
optional = true              # absent manager ⇒ warning, exit stays 0
profiles = ["work"]
install_args = ["--classic"] # adapter-specific passthrough, validated per adapter
```

(`<manager>` is a placeholder for a real adapter name; this fragment is a field
reference, not a parseable manifest on its own.)

Valid manager keys are the adapter names registered for the current OS:
`apt`, `cargo`, `npm`, `winget`, `scoop` (Linux also allows `pnpm`, `go`;
Windows also allows `choco`). A manager key that is not registered on the
current OS is **not** an error — it is reported as `unsupported-os` and skipped,
so one manifest serves both platforms.

### 6.5 Profile resolution

Order of resolution (later wins):

1. Schema defaults.
2. `[settings]`, `[paths]`, `[secrets]`.
3. Active profile chain: `extends` is resolved depth-first; a cycle is a
   validation error. `variables` merge, scalars from the child win.
4. Dotfile filters: `profiles` list, then `exclude_tags`, then profile
   `dotfiles.exclude` globs (matched against `id`).
5. OS overlay (`linux`/`windows`) and `enabled` gating.
6. Profile `packages` overlays are appended and de-duplicated by `name`.
7. Path expansion and normalization (`~`, `${VAR}`, separators, long-path
   prefixing on Windows).

CLI `--profile` and `DOTCTL_PROFILE` override `default_profile`. `--var k=v`
adds ad-hoc template variables for a single run.

### 6.6 Validation invariants

- `id` unique; `source` exists and is repo-relative, no `..` escape.
- No two enabled entries resolve to the same target path (Windows comparison is
  case-folded).
- `encrypted = true` requires `[secrets]` with at least one recipient.
- `target` must resolve inside the user's home or an explicitly allowed root;
  writing to `/etc`, `C:\Windows`, or system roots requires `--allow-system-path`.
- Template syntax is parsed at load time (`template.Parse` on every templated
  source) so syntax errors surface before any write.
- Unknown fields are hard errors (`toml.Decoder.DisallowUnknownFields`), with the
  line number and a "did you mean" suggestion.
- `[[scripts]]` requires an explicit `id` and is never executed without
  `--allow-scripts`.

### 6.7 Deterministic emission

`manifest encode` and `scan --write` emit a canonical form: fixed section order,
alphabetical manager keys, entries sorted by `id`, two-space indentation,
arrays one-per-line above three elements. Golden tests pin the output. User
comments are not preserved by a rewrite, so `scan` requires `--write` and first
writes a timestamped backup (`manifest.toml.bak`) or prints a unified diff for
review (`--review`).

---

## 7. Module and Interface Breakdown

```
┌──────────────────────────── internal/cli ────────────────────────────┐
│ apply │ scan │ secret │ status │ doctor │ …                          │
└───┬──────────┬──────────────┬──────────────┬───────────────┬────────┘
    │          │              │              │               │
┌───▼────┐ ┌───▼────┐ ┌───────▼──────┐ ┌─────▼──────┐ ┌──────▼─────┐
│ apply  │ │ scan   │ │ crypto       │ │ template   │ │ pkgmgr     │
│ engine │ │ engine │ │ engine       │ │ engine     │ │ adapters   │
└───┬────┘ └───┬────┘ └───────┬──────┘ └─────┬──────┘ └──────┬─────┘
    │          │              │              │               │
    └──────────┴──────────────┴──────────────┴───────────────┘
                               │
                    ┌──────────▼───────────┐   ┌──────────────────┐
                    │ fs.FS                │   │ platform.Platform│
                    │ (real / dryrun /mem) │   │ (linux / windows)│
                    └──────────────────────┘   └──────────────────┘
```

### 7.1 Path model

Typed paths prevent the classic bug classes (joining two absolutes, mixing
separators, comparing case-sensitively on Windows). Internally all paths are
forward-slash, absolute, volume-normalized (`C:/Users/…`), expanded.

```go
package path

// AbsPath is an absolute, cleaned, expanded path in internal form:
// forward slashes, uppercase volume on Windows ("C:/Users/me").
type AbsPath string

// RelPath is a path relative to a root. It never starts with a separator.
type RelPath string

// ExtPath is untrusted user input ("~/x", "%APPDATA%\x", "./y").
type ExtPath string

func Expand(e ExtPath, env Env) (AbsPath, error) // ~, ${VAR}, %VAR%
func (a AbsPath) Join(rel RelPath) AbsPath
func (a AbsPath) RelTo(base AbsPath) (RelPath, error)
func (a AbsPath) Key() string          // build-tagged: exact or case-folded
func (a AbsPath) Native() string       // OS-native for syscalls
func (a AbsPath) Extended() string     // Windows: \\?\ form when len > 240
```

`path.Key()` is implemented per OS (`key_linux.go`: identity; `key_windows.go`:
`strings.ToLower` after volume normalization). Deduplication and conflict
detection always compare `Key()`; syscalls always use `Native()`/`Extended()`.

The package name `path` shadows the stdlib package; files import it either
qualified as `dpath "github.com/dotctl/dotctl/internal/path"` or rely on the
local package and alias the stdlib one (`stdpath "path"`) where both are needed.
The same applies to `internal/template` (`gotemplate "text/template"` inside).

### 7.2 Filesystem abstraction

The interface must stay small enough that `--dry-run` is a pure decorator and a
memory implementation is trivial. It covers **only** what dotctl needs: no
`Open`/`Close`, no streaming handles, no `io/fs` alignment.

```go
package fs

type Kind int

const (
    KindUnknown Kind = iota
    KindDir
    KindFile
    KindSymlink
    KindOther
)

type FileInfo struct {
    Path    path.AbsPath
    Kind    Kind
    Size    int64
    Mode    os.FileMode // POSIX bits; on Windows only 0444/0666 map to read-only
    ModTime time.Time
    Link    path.AbsPath // for KindSymlink
}

type DirEntry struct {
    Name string
    Path path.AbsPath
    Kind Kind
    Size int64
}

type WalkFunc func(p path.AbsPath, info FileInfo, err error) error

type WriteOptions struct {
    Mode      os.FileMode
    Overwrite bool
    Newline   string // "preserve" | "lf" | "crlf"
}

// VolumeInfo describes platform capabilities relevant to linking and paths.
type VolumeInfo struct {
    Root          path.AbsPath
    FSType        string // ext4, btrfs, ntfs, drvfs…
    CaseSensitive bool
    MaxPathLen    int    // 4096 linux, 260 or 32767 windows
    SymlinkOK     bool   // write probe result, cached
    JunctionOK    bool   // windows only
    HardlinkOK    bool
}

// FS is intentionally narrow: no file handles, no io/fs coupling.
type FS interface {
    Stat(ctx context.Context, p path.AbsPath) (FileInfo, error)
    Lstat(ctx context.Context, p path.AbsPath) (FileInfo, error)
    ReadFile(ctx context.Context, p path.AbsPath) ([]byte, error)
    ReadDir(ctx context.Context, p path.AbsPath) ([]DirEntry, error)
    WalkDir(ctx context.Context, root path.AbsPath, fn WalkFunc) error

    MkdirAll(ctx context.Context, p path.AbsPath, mode os.FileMode) error
    WriteFile(ctx context.Context, p path.AbsPath, data []byte, opts WriteOptions) error
    Remove(ctx context.Context, p path.AbsPath) error
    RemoveAll(ctx context.Context, p path.AbsPath) error
    Rename(ctx context.Context, oldp, newp path.AbsPath) error
    Chmod(ctx context.Context, p path.AbsPath, mode os.FileMode) error

    Symlink(ctx context.Context, oldp, newp path.AbsPath) error
    Readlink(ctx context.Context, p path.AbsPath) (path.AbsPath, error)
    Link(ctx context.Context, oldp, newp path.AbsPath) error // hardlink

    VolumeInfo(ctx context.Context, p path.AbsPath) (VolumeInfo, error)
    Home(ctx context.Context) (path.AbsPath, error)
}
```

`RealFS` is a thin wrapper over `os` plus four capability probes (symlink,
junction, hardlink, max path), each executed once into a cached `VolumeInfo`:

- Symlink probe: create a temp file and a symlink to it in the state dir; on
  failure classify the error (`ERROR_PRIVILEGE_NOT_HELD` ⇒ Developer Mode
  disabled) and set `SymlinkOK=false`. Never elevate.
- Junction probe (Windows): `FSCTL_SET_REPARSE_POINT` with
  `IO_REPARSE_TAG_MOUNT_POINT`, which does **not** require admin rights.
- Hardlink probe: `os.Link` temp → temp2, requires same volume.
- Max path probe: read the registry `LongPathsEnabled` (Windows) and check the
  embedded `longPathAware` manifest flag; otherwise assume 260.

#### Dry-run as a decorator

```go
// dryrun.go
type Change struct {
    Op        string // "mkdir" | "write" | "link" | "hardlink" | "copy" | "remove" | "chmod"
    Path      path.AbsPath
    Target    path.AbsPath // link target, if any
    Existed   bool
    OldHash   string
    NewHash   string
    NewBytes  []byte // kept for text entries so the differ can render
    Mode      os.FileMode
    Note      string // e.g. "would create parent directory"
}

type DryRunFS struct {
    base   FS
    mu     sync.Mutex
    changes []Change
    overlay map[path.AbsPath]FileInfo // writes visible to later reads
}

func NewDryRunFS(base FS) *DryRunFS
func (d *DryRunFS) Changes() []Change
```

Guarantees that make this sound:

- Reads pass through the real FS **except** for paths already written in this
  dry run, which the overlay answers (mirrors chezmoi's in-memory persistent
  state trick and prevents plan/apply divergence).
- Every mutating method records a `Change` and returns success without touching
  disk.
- `Backup` operations are also recorded, not executed.
- Package installation is *not* routed through `FS`; it is gated by
  `InstallOptions.DryRun` on the adapter, which must return a
  `Result{Planned: true}` instead of executing.

`--dry-run` is therefore one line of wiring:

```go
var f fs.FS = realFS
if cfg.DryRun { f = fs.NewDryRunFS(realFS) }
```

No `if cfg.DryRun` is allowed below `internal/cli` and `internal/pkgmgr`.
A lint rule (`forbidigo` on `os.MkdirAll|os.WriteFile|os.Symlink|os.Link`) and a
CI grep enforce that only `internal/fs` and `internal/apply/state.go` call the
`os` mutators.

### 7.3 Platform abstraction

```go
package platform

type OS string

const (
    Linux   OS = "linux"
    Windows OS = "windows"
    Unknown OS = "unknown"
)

type Arch string // "amd64" | "arm64"

type Capabilities struct {
    Symlink      bool
    Junction     bool
    Hardlink     bool
    Admin        bool // root on linux, elevated token on windows
    LongPaths    bool
    DeveloperMode bool // windows only, best effort
}

type ShellConfig struct {
    ID      string        // "bashrc", "zshrc", "powershell-profile", …
    Kind    string        // "shell"
    Path    path.AbsPath
    Shell   string        // "bash" | "zsh" | "fish" | "pwsh" | "powershell"
    Scope   string        // "user" | "machine"
    Exists  bool
    Detected string       // how it was found: "$PROFILE", "default path", "documents scan"
}

type AppConfig struct {
    ID   string // "vscode", "cursor", "nvim", "windows-terminal"
    Path path.AbsPath // directory or file
    Kind string // "dir" | "file"
}

type Platform interface {
    OS() OS
    Arch() Arch
    Caps() Capabilities                  // probed lazily, cached
    Home() path.AbsPath
    ConfigDir() path.AbsPath             // XDG / %APPDATA%
    StateDir() path.AbsPath              // XDG_STATE / %LOCALAPPDATA%
    CacheDir() path.AbsPath
    RuntimeDir() (path.AbsPath, bool)    // linux only; false on windows

    ShellConfigs(ctx context.Context) ([]ShellConfig, error)
    EditorConfigs(ctx context.Context) ([]AppConfig, error)
    SSHConfigs(ctx context.Context) ([]AppConfig, error)
    TerminalConfigs(ctx context.Context) ([]AppConfig, error) // windows terminal; empty on linux
    WSLConfigs(ctx context.Context) ([]AppConfig, error)      // windows only
    PackageManagerHints() []string       // names to probe, ordered by preference
    DetectDistro(ctx context.Context) (Distro, error) // linux: apt/dnf/pacman family
}

type Distro struct {
    ID     string // "ubuntu", "debian", "fedora", …
    Family string // "debian" | "rhel" | "arch" | "suse" | "unknown"
    WSL    bool
}
```

Implementations live in `platform_linux.go` and `platform_windows.go`;
`unsupported.go` provides a value that returns `ErrUnsupportedOS` for every
method so `--help` and `version` still work on macOS while any real operation
fails with exit 6.

#### 7.3.1 Shell config discovery per OS

**Linux** (ordered, all that exist are candidates):

| ID | Path | Detection |
| --- | --- | --- |
| `bashrc` | `~/.bashrc` | direct stat |
| `bash_profile` | `~/.bash_profile` | direct stat |
| `profile` | `~/.profile` | direct stat |
| `zshrc` | `~/.zshrc` | direct stat |
| `zprofile` | `~/.zprofile` | direct stat |
| `zshenv` | `~/.zshenv` | direct stat |
| `fish_config` | `~/.config/fish/config.fish` | XDG aware |
| `bash_aliases` | `~/.bash_aliases` | direct stat |
| `inputrc` | `~/.inputrc` | direct stat |

`$SHELL` selects the *primary* shell for ordering and for template variable
`.Shell`, but all existing configs are candidates. Files owned by `root` or
under `/etc` are never scanned.

**Windows** (ordered):

| ID | Path | Detection |
| --- | --- | --- |
| `pwsh_profile_allhosts` | `<Documents>/PowerShell/profile.ps1` | `$PROFILE.CurrentUserAllHosts` equivalent, computed from `%USERPROFILE%` + shell `Documents` known-folder |
| `pwsh_profile` | `<Documents>/PowerShell/Microsoft.PowerShell_profile.ps1` | same |
| `powershell5_profile` | `<Documents>/WindowsPowerShell/Microsoft.PowerShell_profile.ps1` | same |
| `psreadline_history_cfg` | `%APPDATA%\Microsoft\Windows\PowerShell\PSReadLine\ConsoleHost_history.txt` | recorded only if `include_history = true` (off by default; contains secrets) |
| `windows_terminal` | `%LOCALAPPDATA%\Packages\Microsoft.WindowsTerminal_*\LocalState\settings.json` | glob over package families; stable and preview store IDs |
| `ohmyposh` | `%LOCALAPPDATA%\Programs\oh-my-posh\themes\*` | optional, theme dir only |
| `git_bash_profile` | `~/.bash_profile`, `~/.bashrc` | only if Git for Windows detected under `%ProgramFiles%\Git` |
| `wslconfig` | `%USERPROFILE%\.wslconfig` | direct stat |
| `wsl_distro_config` | `\\wsl.localhost\<distro>\etc\wsl.conf` | read-only detection; flagged `external = true` |

WSL policy: WSL distro files are **discovered and reported, never applied**.
They live outside the Windows filesystem semantics (permissions, line endings,
`/etc` ownership), and writing them from a Windows process is unreliable.
`scan` marks them `managed = false`; the manifest records them under
`[scan.notes]` so the user sees them. Native WSL management is future work
(§15).

#### 7.3.2 Editor config discovery per OS

| Editor | Linux | Windows |
| --- | --- | --- |
| VS Code | `~/.config/Code/User/settings.json`, `keybindings.json`, `snippets/` | `%APPDATA%\Code\User\settings.json` (+ keybindings, snippets) |
| VS Code Insiders | `~/.config/Code - Insiders/User/` | `%APPDATA%\Code - Insiders\User\` |
| Cursor | `~/.config/Cursor/User/` | `%APPDATA%\Cursor\User\` |
| VSCodium | `~/.config/VSCodium/User/` | `%APPDATA%\VSCodium\User\` |
| Neovim | `~/.config/nvim/` | `%LOCALAPPDATA%\nvim\` |
| Vim | `~/.vimrc`, `~/.vim/` | `%USERPROFILE%\.vimrc`, `%USERPROFILE%\vimfiles\` |
| JetBrains | `~/.config/JetBrains/<product>/` | `%APPDATA%\JetBrains\<product>\` |
| Sublime Text | `~/.config/sublime-text/Packages/User/` | `%APPDATA%\Sublime Text\Packages\User\` |
| Zed | `~/.config/zed/settings.json` | `%APPDATA%\Zed\settings.json` |

Mapping rule: never hardcode `%APPDATA%` — resolve it through
`platform.ConfigDir()`/environment, because portable installs and redirected
profiles (`%APPDATA%` on a network share) break assumptions. Every detected app
is a candidate with a stable `id` (`vscode`, `cursor`, …) so the manifest is
portable across machines.

SSH: `~/.ssh` (`%USERPROFILE%\.ssh`) → `config`, `config.d/*`, `known_hosts`,
`allowed_signers` are candidates. Private keys (`id_*`, `*.pem`, `*.ppk`) are
detected and recorded with `encrypted = true` **but excluded from `--write`
unless `scan.include_private_keys = true`**, because publishing them even
encrypted with a weak password is a footgun. `authorized_keys` is never scanned
(it is not user config in the same sense and is machine-local).

### 7.4 Package manager adapters

The adapter surface must express "not installed", "not on this OS", "needs
privileges", and "broken CLI" as data, so `apply` degrades gracefully instead of
failing.

```go
package pkgmgr

type Availability int

const (
    Available        Availability = iota // CLI present, query works
    CLIMissing                           // manager is not installed
    UnsupportedOS                        // manager has no adapter for this OS
    NeedsPrivilege                       // requires sudo/admin that is unavailable non-interactively
    NeedsSetup                           // e.g. scoop bucket missing, winget source not agreed
    Broken                               // CLI present but query/version check failed
)

type AvailabilityReport struct {
    Manager     string
    OS          platform.OS
    State       Availability
    CLIPath     string // "" when missing
    Version     string
    Reason      string // human-readable: "winget not found in PATH"
    Remediation string // "install App Installer from the Microsoft Store"
    Elevated    bool
}

type Spec struct {
    Name        string
    Version     string   // empty = latest/any
    Optional    bool
    Profiles    []string
    InstallArgs []string // adapter-validated passthrough
}

type InstalledPackage struct {
    Name    string
    Version string
    Source  string // "apt", "winget", "scoop:extras", …
}

type InstallOptions struct {
    DryRun  bool
    Elevated bool
    Timeout time.Duration
    OnProgress func(Event)
}

type Result struct {
    Spec    Spec
    Status  ResultStatus // Installed | AlreadyPresent | Planned | Failed | Skipped
    Version string
    Err     error
    Output  string // truncated, secret-free
}

type Manager interface {
    Name() string                       // "apt", "winget", …
    SupportedOS() []platform.OS
    Probe(ctx context.Context) AvailabilityReport
    Installed(ctx context.Context) ([]InstalledPackage, error)
    Install(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}

// Optional extensions; adapters that cannot support them return ErrUnsupported.
type Upgrader interface {
    Upgrade(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}
type Remover interface {
    Remove(ctx context.Context, specs []Spec, opts InstallOptions) ([]Result, error)
}

type Registry interface {
    For(goos platform.OS) []Manager
    Get(name string) (Manager, bool)
}
```

Adapter behaviour contract:

1. `Probe` is cheap, never prompts, never elevates, and is safe in `--dry-run`.
2. `Installed` must be parseable and offline-free of user interaction; failures
   degrade to `([]InstalledPackage{}, err)` and `apply` treats a query failure as
   `Broken` (warning, skip).
3. `Install` is **idempotent at the adapter level**: it re-queries the installed
   set, filters out `AlreadyPresent` specs, and returns `Result{Status:
   AlreadyPresent}` instead of invoking the CLI again.
4. `Install` with `opts.DryRun` returns `Planned` results and constructs no
   commands.
5. Every command line is built as `[]string` args — never a shell string — so
   quoting differences between `cmd.exe`, PowerShell, and POSIX shells are
   irrelevant. `exec.CommandContext` only.
6. Output is captured, truncated to 8 KiB per invocation, scrubbed of
   `--password`-like tokens, and surfaced on failure. No logging of full
   command lines containing tokens.
7. Timeouts come from `InstallOptions.Timeout` (default 15m per manager,
   sequential installs within a manager, managers in parallel via `errgroup`
   capped at 2).

#### 7.4.1 Adapter implementations

| Manager | OS | Probe | Installed query | Install invocation | Notes |
| --- | --- | --- | --- | --- | --- |
| `apt` | Linux | `apt-get --version`, family `debian` | `dpkg-query -W -f='${Package} ${Version}\n'` | `sudo -n apt-get install -y --no-install-recommends <pkgs>` with `DEBIAN_FRONTEND=noninteractive` | `sudo -n` fails ⇒ `NeedsPrivilege`; root ⇒ no sudo. `apt-get update` only with `--refresh`. |
| `cargo` | Linux, Windows | `cargo --version` | `cargo install --list` (text parse, stable format) | `cargo install --locked <pkgs>` | Missing `--locked` deps cause long builds; timeout 30m default. |
| `npm` | Linux, Windows | `npm --version` | `npm ls -g --depth=0 --json` | `npm install -g <pkgs>` | JSON parse; peer-dep warnings ignored. Windows: prefer `npm.cmd` resolved via `PATHEXT`. |
| `pnpm` | Linux, Windows | `pnpm --version` | `pnpm ls -g --json` | `pnpm add -g <pkgs>` | Optional adapter; absent ⇒ skip. |
| `winget` | Windows | `winget --version` | `winget list --accept-source-agreements --disable-interactivity` | `winget install --id <id> --exact --silent --accept-package-agreements --accept-source-agreements --source winget` | IDs are exact; `--source winget` avoids msstore prompts. Per-user by default. `CLIMissing` on Windows Server/LTSC without App Installer, with remediation text. |
| `scoop` | Windows | `scoop --version` via `scoop.cmd`/`scoop.ps1` | `scoop export` (JSON) or `scoop list` parse | `scoop install <pkgs>` | Requires PowerShell with `RemoteSigned`; `NeedsSetup` if the `main` bucket is missing (`scoop bucket add main` remediation). Never runs elevated. |
| `choco` | Windows (stretch) | `choco --version` | `choco list --local-only -r` | `choco install -y <pkgs>` | Requires admin; `NeedsPrivilege` otherwise. Marked experimental. |
| `go` | Linux, Windows | `go version` | `go version -m <bin>` is not enumerable ⇒ query only via state | `go install <pkg>@latest` | Stretch; only useful for a fixed tool list with known binaries. |

Windows CLI resolution details:

- winget is an App Execution Alias (`winget.exe` under
  `%LOCALAPPDATA%\Microsoft\WindowsApps`). Enumerate aliases even when PATH is
  not refreshed in the current session, and bail out with a clear message if the
  store alias is disabled.
- scoop is a PowerShell shim (`scoop.ps1`, `scoop.cmd`). Invoke through
  `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File
  scoop.ps1 …` only as a fallback; prefer `scoop.cmd`.
- Never invoke `cmd /c` with a concatenated string.

Registry assembly uses build tags:

```go
// registry_linux.go
//go:build linux
func defaultManagers(d platform.Distro) []pkgmgr.Manager {
    ms := []pkgmgr.Manager{cargo.New(), npm.New(), pnpm.New()}
    if d.Family == "debian" { ms = append([]pkgmgr.Manager{apt.New()}, ms...) }
    return ms
}

// registry_windows.go
//go:build windows
func defaultManagers(_ platform.Distro) []pkgmgr.Manager {
    return []pkgmgr.Manager{winget.New(), scoop.New(), cargo.New(), npm.New(), choco.New()}
}
```

Cross-OS manifest keys remain valid: `[packages.apt]` on Windows resolves to a
synthetic adapter whose `Probe` returns `UnsupportedOS`, so nothing errors.

### 7.5 Crypto engine (age)

age is chosen over a custom XChaCha20-Poly1305 construction (ADR-0001):
audited reference implementation, standard file format, X25519 key agreement,
human-readable `age1…` recipients, and native passphrase (scrypt) mode without
inventing KDF parameters.

```go
package crypto

type Engine interface {
    // Encrypt writes an age-encrypted ASCII-armored or binary stream.
    Encrypt(ctx context.Context, dst io.Writer, src io.Reader) error
    // Decrypt writes plaintext to dst.
    Decrypt(ctx context.Context, dst io.Writer, src io.Reader) error
    // EncryptFile/DecryptFile are path-based conveniences that use fs.FS.
    Recipients() []age.Recipient
    Identities(ctx context.Context) ([]age.Identity, error)
}

type Options struct {
    Armor     bool          // armored output: reviewable diffs, larger files
    Recipients []age.Recipient
    Identities []age.Identity
    Password  []byte        // scrypt mode; cleared after use
    MaxBytes  int64         // guard: 64 MiB default
}

// KeyProvider resolves identities in a documented precedence order.
type KeyProvider interface {
    Name() string
    Identity(ctx context.Context) (age.Identity, error)
    Available(ctx context.Context) bool
}
```

Identity resolution order (first that works, all failures reported together):

1. `--identity <path>` flag.
2. `DOTCTL_AGE_KEY` (inline `AGE-SECRET-KEY-1…`) or `DOTCTL_AGE_KEY_FILE`.
3. `secrets.identity_file` from the manifest (`~/.config/dotctl/age.key`,
   `%APPDATA%\dotctl\age.key`).
4. OS keyring: Windows Credential Manager (`wincred`), Linux Secret Service
   (`D-Bus`, M4 stretch).
5. Interactive master password → `age.NewScryptIdentity`.

Key material rules:

- Identity files are created with mode `0600` on Linux and an ACL restricted to
  the current user on Windows; `doctor` and every load verify this and warn
  loudly (never silently proceed with world-readable keys).
- The repo `.gitignore` created by `init` includes `*.age.key`, `age.key`,
  `*.key`, and `secrets/vault.age.plain`.
- Public recipients live in the manifest; the identity never does.
- `secret rekey` decrypts with the old identity set and re-encrypts to the new
  recipient list, writing to a temp file and atomically replacing, with a
  backup in the state dir.
- Passphrase mode: `age.NewScryptRecipient` with default work factor. age has
  no textual scrypt *recipient*, so the manifest carries only
  `secrets.passphrase = true`; the passphrase itself is supplied through
  `DOTCTL_AGE_PASSWORD` (or an interactive prompt) and is never stored.
  Because a passphrase is not a recipient, a machine in passphrase mode cannot
  be one of several independent recipients of the same file.
- Armor is the default for `.age` files stored in git so diffs are text; binary
  mode is available with `--binary`.
- Crypto errors never include plaintext or key material. `ErrWrongIdentity` is
  distinguished from `ErrCorruptCiphertext` for actionable messages.
- Memory hygiene is best-effort in Go: password buffers are zeroed after use;
  the doc notes that Go cannot guarantee no copies, and that secrets are
  transient in-process only.

Secret bundles (`secrets.vault`) are encrypted TOML:

```toml
# plaintext inside secrets/vault.age (flat TOML map)
github_token = "ghp_…"
proxy = "http://user:pass@proxy:3128"
```

Templates consume them by name: `{{ secret "github_token" }}`. Whole-file
encrypted dotfiles use the same engine with `encrypted = true`; content is
decrypted in memory, optionally templated, then written.

Threat model, stated plainly: dotctl protects secrets **at rest in the public
repo** and in transit through git. It does not protect against a compromised
local machine, a keylogger, process memory inspection, or a malicious
dependency. Backups of decrypted targets are a real leak vector, so plaintext
secret-derived targets are excluded from backups by default
(`backup.exclude_secret_targets`, default `true`) — their restore requires
re-running `apply`.

### 7.6 Template engine

```go
package template

type Data struct {
    OS         string            // "linux" | "windows"
    Arch       string            // "amd64" | "arm64"
    Hostname   string
    User       string
    Home       string            // native-ish path from PathModel
    Profile    string
    Shell      string            // primary shell id
    IsWSL      bool
    Env        map[string]string // read-only accessor
    Vars       map[string]any    // profile variables + --var
    Secret     func(name string) (string, error)
    Now        func() time.Time  // injected for deterministic tests
}

type Renderer interface {
    Render(ctx context.Context, id string, src []byte, data Data) ([]byte, error)
    // ParseAll validates every templated source at manifest load time.
    ParseAll(ctx context.Context, sources map[string][]byte) error
}

type Engine struct {
    funcs template.FuncMap
    delims [2]string // configurable, default {{ }}
}
```

Semantics:

- `text/template` with `Option("missingkey=error")` — unresolved map keys fail
  loudly instead of rendering `<no value>` into a shell rc file.
- Deterministic: no `Sprig`, no random, no wall-clock unless `Now` is injected.
  Golden tests pin rendered output.
- OS conditionals are explicit:
  `{{ if isWindows }}…{{ else }}…{{ end }}` and
  `{{ if eq .OS "linux" }}…{{ end }}`. Both are supported; `isWindows` compiles
  to `.OS == "windows"` so there is one source of truth.
- Newline normalization happens **after** rendering, from the resolved
  `newline` setting, so a Windows-rendered `.gitconfig` does not produce mixed
  EOLs.
- Function set (complete, no more): `secret`, `env`, `default`, `required`,
  `upper`, `lower`, `title`, `trim`, `replace`, `contains`, `hasPrefix`,
  `hasSuffix`, `join`, `split`, `quote` (shell-safe), `toJson`, `fromJson`,
  `toToml`, `expandPath`, `home`, `hostname`, `user`, `os`, `arch`, `isWindows`,
  `isLinux`, `isWSL`, `profileVar`, `include`, `now`, `fail`.
- `include` pulls a file from `templates/partials/` only; path traversal is
  rejected. Partials are parsed once and cached.
- Render failures carry the source id, template line, and a redacted excerpt
  (never a rendered secret value).
- Templating a binary file is a validation error; extension sniffing plus a NUL
  byte check.

Profiles: `profileVar "editor"` and `.Vars.editor` are equivalent. Profile
variables are merged in the resolution order from §6.5.

### 7.7 Scan subsystem

```go
package scan

type Confidence int // High | Medium | Low

type Candidate struct {
    ID        string          // stable: "gitconfig", "vscode-settings", …
    Source    path.RelPath    // suggested repo path, e.g. "git/gitconfig"
    Target    path.AbsPath    // absolute detected path
    Kind      string          // "file" | "tree"
    OS        platform.OS
    Detector  string          // "git", "shell", "editor", "ssh"
    Encrypted bool            // detected private key
    Managed   bool            // false ⇒ report only (WSL files)
    Confidence Confidence
    Note      string
}

type Detector interface {
    ID() string
    OSes() []platform.OS
    Detect(ctx context.Context, p platform.Platform, f fs.FS, cfg manifest.ScanConfig) ([]Candidate, error)
}

type Scanner struct {
    detectors []Detector
    fs        fs.FS
    platform  platform.Platform
}

func (s *Scanner) Run(ctx context.Context, cfg manifest.ScanConfig) (Result, error)

type Result struct {
    Candidates []Candidate
    Managers   []pkgmgr.AvailabilityReport
    Warnings   []string
}
```

`scan` pipeline:

1. Refuse to run without an existing repo root unless `--init` (avoids
   scattering manifests).
2. Run detectors per OS, in parallel with a bounded `errgroup`; a failing
   detector is a warning, never a fatal error.
3. Drop candidates matching `scan.ignore` (doublestar globs, matched against
   both normalized absolute path and `~`-relative form).
4. Deduplicate by `path.Key()`; prefer higher confidence, then OS-native.
5. Map each `Target` to a suggested `Source` using a deterministic layout:
   `git/`, `shell/`, `editor/<app>/`, `ssh/`, `windows/`, `packages/`.
6. Probe package managers (`registry.For(OS)`) and merge results into
   `[packages.<manager>]` suggestions only when the manager is `Available`;
   `CLIMissing` managers are omitted rather than written as empty sections.
7. Merge with an existing manifest: existing `id`s keep **all** user fields
   (`encrypted`, `templated`, `link`, `mode`, `profiles`, `tags`); only `source`
   and `target` refresh when they differ, and the change is annotated in the
   review diff. New candidates are appended. Manifest entries absent from the
   scan are **never deleted** automatically; they are listed as
   "no longer detected" for manual removal.
8. Default output is the proposed manifest on stdout plus a change summary;
   `--write` writes it atomically after backing up the old file; `--review`
   prints a unified diff and exits 0.
9. `--json` emits the candidate list and manager reports for scripting.

### 7.8 Apply engine

```go
package apply

type Engine struct {
    fs      fs.FS          // real or dry-run
    st      *StateStore
    crypto  crypto.Engine
    tmpl    template.Renderer
    backup  *Backup
    log     *slog.Logger
}

type Options struct {
    DryRun    bool
    Force     bool
    Keep      bool           // on conflict: keep target, skip entry
    Only      Filter         // ids, tags, "files", "packages"
    AllowScripts bool
    Strict    bool
}

func (e *Engine) Plan(ctx context.Context, m *manifest.Resolved) (*Plan, error)
func (e *Engine) Diff(ctx context.Context, p *Plan) (*DiffSet, error)
func (e *Engine) Apply(ctx context.Context, p *Plan, opts Options) (Report, error)
```

Plan building per entry:

```
target kind/state     desired link/mode/content     action
─────────────────────────────────────────────────────────────────────
absent                any                            mkdir + write/link
present, same hash    same mode + same kind          noop
present, hash ≠ state present, hash = desired      noop (external match)
present, hash ≠ state  desired differs              drift → conflict
present, hash = state  desired differs              backup + write
```

`Report` aggregates `[]EntryResult` and `[]pkgmgr.Result`, with counts used for
exit-code selection (3 for conflicts, 4 for partial package failure).

Backups:

- Content-addressed store: `<state>/backups/blobs/<sha256>` written once.
- Snapshot metadata: `<state>/backups/snapshots/<RFC3339>-<rand>/manifest.json`
  mapping target → blob hash + mode + kind + timestamp.
- `backup restore <id>` re-materializes the snapshot; `backup prune` keeps the
  newest `settings.backup_keep` snapshots and garbage-collects unreferenced
  blobs.
- Backups happen **before** the first mutating action of an entry, never for
  `noop`.
- Windows: preserving ACLs is out of scope; documented. Read-only attributes are
  cleared before replacement and restored after.

Link strategy resolution (`auto`):

| OS | `auto` order | Rationale |
| --- | --- | --- |
| Linux | symlink → hardlink → copy | Native, expected by POSIX tooling. |
| Windows | copy → junction (dirs) → hardlink → symlink | Copy always works; junctions cover directories without admin; symlinks only when Developer Mode/admin is detected; hardlinks break on cross-volume and on editors that replace files by rename, so they are opt-in only. |

Windows symlink policy in detail:

- Detect capability by probing, not by assuming. `CreateSymbolicLinkW` with
  `SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE` is attempted; if it fails with
  `ERROR_PRIVILEGE_NOT_HELD`, mark `SymlinkOK=false` and explain: "symlinks
  require Developer Mode or an elevated shell; set `link = "copy"` (default) or
  enable Developer Mode."
- Never request elevation and never silently retry elevated.
- Directory entries (`kind = "tree"`) prefer junctions when symlinks are
  unavailable: junction creation needs no privilege, but target paths must be
  absolute local NTFS paths. Junctions are noted in `status` because some tools
  do not traverse them as expected.
- `copy` mode records a content hash in `EntryState` so external edits are
  detected as drift (a copy has no inherent link to detect divergence).
- Antivirus/file locks produce `ERROR_SHARING_VIOLATION`; the applier retries
  with jitter (5 attempts, 50–800 ms) before failing with a remediation hint.

State store:

```json
{
  "version": 1,
  "machine": "kifoks-laptop",
  "generated_at": "2026-11-28T21:00:00Z",
  "entries": {
    "gitconfig": {
      "target": "/home/me/.gitconfig",
      "kind": "file",
      "mode": "0644",
      "sha256": "…",
      "source_id": "gitconfig",
      "link": "symlink",
      "applied_at": "2026-11-28T20:58:11Z"
    }
  },
  "packages": {
    "apt": { "neovim": "0.10.2-1" }
  },
  "scripts": { "reload-shell": "sha256:…" }
}
```

Writes are atomic (`temp` + `rename`), guarded by an exclusive lock on
`<state>/state.lock` (5s timeout, then exit 1 with "another dotctl is running").
The file is mode `0600` and contains hashes, not contents.

### 7.9 CLI layer and wiring

```go
type Config struct {
    Repo      path.AbsPath
    Manifest  path.AbsPath
    Profile   string
    DryRun    bool
    Yes       bool
    JSON      bool
    Verbose   int
    Offline   bool
    Vars      map[string]string

    platform platform.Platform
    fs       fs.FS
    log      *slog.Logger
}
```

Wiring in `persistentPreRunE`: resolve repo (flag → `DOTCTL_REPO` → walk up for
`manifest.toml`), create `RealFS`, wrap in `NewDryRunFS` if `DryRun`, create
`Platform`, open `StateStore` and lock (skipped for `init`, `scan --review`,
`version`, `doctor`), set up `slog` (text on TTY, JSON with `--json`), then
delegate. `ErrUnsupportedOS`, `ErrConflict`, `ErrSecrets` map to exit codes in
one place (`cli/errors.go`).

User-facing UX rules: every destructive action names the exact path; `apply`
prints a plan summary before writing (`3 to update, 1 to link, 2 packages`);
progress is a single line overwritten per entry, never a spinner that corrupts
piped output; `--json` is line-delimited JSON events (`start`, `plan`,
`change`, `package`, `summary`, `error`).

---

## 8. Windows-Specific Engineering

### 8.1 Paths

- Resolve `%APPDATA%`, `%LOCALAPPDATA%`, `%USERPROFILE%`, `%ProgramData%` from
  the environment, but fall back to shell known folders via
  `SHGetKnownFolderPath` when they are missing or redirected. Env vars can be
  absent in services/scheduled tasks.
- Keep the internal form `C:/Users/me/…`; never compare with `\` variants.
- `Extended()` prefixes `\\?\` (and `\\?\UNC\` for shares) when the path
  exceeds 240 characters *or* when `LongPaths` is false and the path exceeds
  260. All FS implementations route through it.
- Reject reserved names (`CON`, `PRN`, `AUX`, `NUL`, `COM1-9`, `LPT1-9`) and
  trailing dots/spaces at validation time with a precise error.
- Refuse targets under `C:\Windows`, `%ProgramFiles%`, or the repo itself.

### 8.2 Line endings and encoding

`newline = "preserve"` by default; `scan` records the dominant EOL per candidate
in its note. Template output is normalized per the resolved setting. UTF-8 BOMs
are preserved when detected, and adding one is opt-in (`bom = true`).

### 8.3 Links

Covered in §7.8. Summary: copy default, junction for trees, symlink only after a
successful unprivileged probe, hardlink opt-in. `doctor` reports all four
capabilities and suggests Developer Mode when symlinks are unavailable.

### 8.4 Package managers

- `winget`: version differences across Windows 10/11 produce different flags;
  probe the version and gate flags (`--disable-interactivity` needs a recent
  version). Exact IDs (`--id X --exact`) prevent fuzzy matches. `msstore`
  source is avoided by default.
- `scoop`: PowerShell execution policy and bucket setup are common failure
  modes; probe both and return `NeedsSetup` with the exact remediation command.
  Never run elevated (breaks per-user installation semantics).
- `choco` (stretch): admin-only; `NeedsPrivilege` when not elevated.
- `npm`/`cargo`: resolve `.cmd`/`.exe` shims via `PATHEXT`, not bare names; Go's
  `exec.LookPath` handles this, but tests must cover `npm.cmd`.

### 8.5 Concurrency, locks, antivirus

File replacement uses `MoveFileEx(MOVEFILE_REPLACE_EXISTING)` semantics
(`os.Rename` on Windows is close but fails across volumes and when the target is
open). Fallback sequence: rename → copy+delete → retry with backoff. Antivirus
and indexer locks are expected; retries are bounded and the final error names the
file and suggests closing the editor.

---

## 9. Linux-Specific Engineering

- Respect `XDG_*` variables; fall back to `~/.config`, `~/.local/state`,
  `~/.cache`.
- apt: `sudo -n` probe (`sudo -n true`), never prompt from a non-TTY; if the
  invocation is not a TTY, require `--yes` and print the exact sudo command the
  user should run otherwise.
- Distro detection: `/etc/os-release` (`ID`, `ID_LIKE`) plus presence of
  `dpkg`/`rpm`/`pacman`; only `debian`/`ubuntu` families get an apt adapter in
  M2 (M4 may add `dnf`/`pacman`).
- WSL detection: `/proc/sys/kernel/osrelease` contains `microsoft`; set
  `.IsWSL` in templates and prefer `copy` links when the target is on `/mnt/c`
  (DrvFs cannot create POSIX symlinks).
- Permissions: apply `mode` from the manifest with `Chmod`; report umask
  surprises. Ownership changes are out of scope.
- Shell configs: as in §7.3.1. `--shell` ordering is informational only.

---

## 10. Security Model

| Threat | Mitigation |
| --- | --- |
| Secret committed in plaintext | age ciphertext only; `init` writes `.gitignore`; `doctor` scans the repo for high-entropy strings and known key prefixes. |
| Identity leaked | Identity lives outside the repo; permission/ACL check on every load; `secret rekey` after any suspected leak. |
| Weak master password | scrypt recipient with age defaults; `doctor` warns if the password is under 12 chars at creation time (warning, not block). |
| Replay/substitution of ciphertext | age is authenticated (ChaCha20-Poly1305); decryption failure is fatal, never falls back to plaintext. |
| Malicious manifest paths | target must be under home or an explicitly allowed root; no `..` in `source`; no symlink traversal when writing (open with `O_NOFOLLOW`-equivalent checks, `Lstat` parents on Linux). |
| Command injection via manifest | package installs use argv arrays, never shell strings; `install_args` are allowlisted per adapter; `[[scripts]]` require `--allow-scripts`. |
| Secrets in logs/errors | redaction layer in `slog` handler keyed on `secrets.refs` names and `value` fields; adapter output scrubbed. |
| Backup leak | plaintext backups of secret-derived targets disabled by default. |
| Wrong-key decryption on another machine | recipients in manifest act as the source of truth; error names the mismatched recipient fingerprint, not the key. |

Repo hygiene for a public repo: `.gitignore` covers `*.age.key`,
`secrets/*.plain`, `.dotctl/`, `manifest.toml.bak`; CI runs `gitleaks` and
`detect-secrets` over the tree.

---

## 11. Testing Strategy

| Layer | Tool | Scope |
| --- | --- | --- |
| Unit | `go test` + `testify` + `memfs` | manifest load/validate/merge/encode, path expand/key, profile resolution, template rendering, diff engine, plan building, link strategy decisions. |
| Golden | `testdata/golden` | Canonical manifest emission, rendered templates, diffs, scan JSON. `-update` flag regenerates. |
| CLI E2E | `testscript` + `testdata/scripts/*.txtar` | Real binary in a temp `HOME`/`USERPROFILE`; assertions on exit code, stdout, filesystem state. Uses `DOTCTL_FAKE_*` seams to simulate package managers. |
| Linux integration | `testcontainers-go` | `ubuntu:24.04`, `debian:12`, `fedora:40` (negative apt test). Installs the built binary, runs scan/apply/idempotency, checks package installs in a real apt environment with a local file repo to avoid network flakiness. |
| Windows integration | GitHub Actions `windows-latest` | Real binary, real `%APPDATA%`, PowerShell profile discovery, winget probe, copy/junction/hardlink matrix, long-path test with a 300-char target. |
| Concurrency | `-race`, parallel apply on disjoint entries | Lock correctness, state atomicity. |
| Fuzz | `go test -fuzz` | TOML decoding, path expansion, template function argument parsing. |

Deterministic seams (all injected, never global mutable state):

- `pkgmgr.Execer` — records and fakes command execution; enforces "no shell".
- `platform.Platform` — fake with a fixed home, fake config dirs, fake caps.
- `fs.FS` — `memfs` for logic; `RealFS` only in integration.
- `template.Data.Now` — fixed clock.

Key invariants asserted in tests:

1. `apply` twice ⇒ second run reports zero changes (idempotency).
2. `apply --dry-run` leaves the filesystem byte-identical (hash the temp home).
3. Every overwrite has a restorable backup.
4. `scan` on identical trees is byte-stable (golden).
5. Missing package manager never changes the files exit code to non-zero when
   `optional = true` / `strict_packages = false`.
6. Windows path collision detection is case-insensitive.

---

## 12. CI and Distribution

`ci.yml` matrix (required checks):

- `go vet`, `golangci-lint` (includes `forbidigo` for `os.MkdirAll` etc.).
- `go test ./... -race` on `ubuntu-latest` and `windows-latest`.
- `go test ./... -run TestScript` on both OSes.
- Cross-compile gate: `GOOS=linux|windows GOARCH=amd64|arm64 go build ./...`
  (4 combinations, `CGO_ENABLED=0`). macOS is not built; a `go build` on darwin
  is expected to fail with `build constraints exclude all Go files` **or** to
  compile while every operation returns exit 6 — the unsupported stub keeps
  `go install` friendlier, and the release matrix simply has no darwin target.
- A guard job that greps `cmd/`, `internal/`, `pkg/`, and `.goreleaser.yaml`
  for `brew`, `Homebrew`, `darwin`, `GOOS=darwin` and fails CI on any hit
  (documentation prose is excluded from the scan).

`integration.yml`: `testcontainers-go` jobs on a nightly schedule and on PRs
touching `internal/pkgmgr/**`, `internal/fs/**`, or `internal/apply/**`
(containers are slow, so they are not on every push). Windows-specific scenarios
run on `windows-latest` (and `windows-11-arm` once the runner is generally
available) as part of `ci.yml`.

`.goreleaser.yaml` essentials:

```yaml
builds:
  - id: dotctl
    main: ./cmd/dotctl
    env: [CGO_ENABLED=0]
    flags: [-trimpath]
    ldflags: [-s, -w, -X main.version={{.Version}}, -X main.commit={{.Commit}}, -X main.date={{.Date}}]
    goos: [linux, windows]
    goarch: [amd64, arm64]
    ignore:
      - goos: darwin        # belt and braces; darwin is not in goos anyway
archives:
  - format: tar.gz
    format_overrides:
      - goos: windows
        format: zip
checksum:
  name_template: checksums.txt
signs:
  - cmd: cosign
    artifacts: checksum
sboms:
  - artifacts: archive
```

Publication: GitHub Releases (primary), plus `winget-pkgs` manifests
(`dotctl.dotctl`) and a Scoop bucket definition, generated by CI from the
release assets. **No Homebrew formula and no macOS bottle are ever published.**

Binary hygiene: reproducible builds verified by rebuilding and comparing
hashes; release artifacts signed with cosign keyless (OIDC); SBOM attached.
Windows binaries are Authenticode-signed in M4 if a certificate is available;
until then `apply`/`doctor` warns on SmartScreen-unknown publishers only in
`--verbose`.

Install paths documented: `go install github.com/dotctl/dotctl/cmd/dotctl@latest`,
direct release download, `winget install dotctl`, `scoop install dotctl`,
`apt`/`yum` repo as M5 stretch.

---

## 13. Four-Milestone Plan

### M1 — CLI skeleton and foundations

**Scope**

- Repo scaffold per §4, `go.mod` (module
  `github.com/dotctl/dotctl`), lint config, Makefile, CI skeleton.
- Cobra root with global flags, exit-code mapping, slog setup, TTY/color
  detection, `version`, `completion`.
- `path` package (types, expansion, per-OS keys) and `fs.FS` with `RealFS`
  (both OSes), `memfs`, and `DryRunFS` decorator.
- `platform.Platform` for Linux and Windows: caps probing, config/state/cache
  dirs, `Distro` detection, `unsupported` stub.
- `manifest` load/validate/encode for the full schema, with strict decoding and
  precise errors; `dotctl manifest fmt|validate`.
- `init` (repo skeleton, `.gitignore`) and `doctor` (caps, paths, key perms).
- State store + lock skeleton (read-only in M1).

**Acceptance criteria**

1. `dotctl version`, `--help`, and `completion bash|zsh|powershell` work on
   Linux and Windows, amd64 and arm64, from one binary each.
2. `GOOS=darwin go build` fails or produces a binary where every real command
   exits 6 with a clear message; no `darwin` release target exists.
3. A malformed `manifest.toml` reports the line, column, and field, exit code 2.
4. `manifest fmt` is idempotent and matches golden files byte-for-byte.
5. `platform` unit tests pass on both OSes with fakes; caps probes covered by
   integration tests (symlink denied scenario included).
6. `go test ./... -race` green on `ubuntu-latest` and `windows-latest`.
7. No `os.MkdirAll`/`os.WriteFile` outside `internal/fs` (lint gate).

**Risks**: Windows capability probing semantics; env var redirection. Mitigated
by fakes plus early `windows-latest` runs in week 1, not week 6.

### M2 — `scan` + manifest generation + secrets

**Scope**

- Detector framework and the detectors from §7.3.1/§7.3.2 (git, shell per OS,
  editors, SSH, Windows Terminal, WSL read-only, package-manager presence).
- Candidate model, ignore globs, dedup, deterministic source mapping.
- Manifest merge policy + `scan`, `scan --write`, `scan --review`, `--json`;
  backup of the previous manifest; golden tests for the emitted TOML.
- `crypto` engine on age: keygen, encrypt/decrypt, vault format, scrypt
  passphrase mode, identity precedence, `secret list|encrypt|decrypt|rekey`.
- `.gitignore` generation and secret-hygiene checks in `doctor`.

**Acceptance criteria**

1. On a fixture Linux home, `scan` finds `.bashrc`, `.zshrc`, `.gitconfig`,
   `.ssh/config`, VS Code settings, and detects apt+cargo+npm presence; output
   matches golden manifest.
2. On a fixture Windows home, `scan` finds PowerShell profiles (both host
   variants), Windows Terminal settings, `%APPDATA%\Code\User\settings.json`,
   `.gitconfig`, `.ssh\config`; detects winget/scoop when present.
3. Running `scan --write` twice is byte-idempotent; a third run reports zero
   changes.
4. `scan` never writes without `--write`; `--write` always leaves a backup.
5. SSH private keys are never proposed for commit unless
   `include_private_keys = true`, and even then default to `encrypted = true`.
6. `dotctl secret encrypt x | dotctl secret decrypt` round-trips; tampering one
   ciphertext byte yields a clear auth failure and exit 5.
7. Wrong identity ⇒ exit 5 with the recipient fingerprint; no plaintext in any
   error or log line (test asserts redaction).
8. `rekey` rotates recipients atomically; a crash mid-write leaves the old vault
   intact.
9. Fuzz tests for TOML and path expansion run clean for 60s in CI (nightly).

**Risks**: `$PROFILE` resolution without launching PowerShell (use the
`Documents` known folder + shell directory conventions, and cross-check with
`pwsh -NoProfile -Command '$PROFILE'` only when `pwsh` exists); WSL mount access
failures (`\\wsl.localhost` unavailable when no distro is running) must degrade
to a warning.

### M3 — `apply`, dry-run, backup, templates, profiles

**Scope**

- Planner, differ, applier, backup store, `EntryState`, conflict handling,
  idempotency, `--only`, `--force`, `--keep`.
- Link strategies per OS incl. junction/copy/hardlink on Windows.
- Template engine + function set + partials; `--var`; profile resolution
  (`extends`, tags, overlays, package additions).
- Package adapters for apt/cargo/npm/winget/scoop (+choco behind a feature flag),
  availability reporting, soft degradation, `--skip-packages`.
- `add`, `edit`, `status`, `diff`, `backup list|restore|prune`, `profile use`.
- `[[scripts]]` execution gated behind `--allow-scripts`.

**Acceptance criteria**

1. `apply --dry-run` on a clean machine prints a unified diff per entry plus a
   package plan, exits 0 (or 1 if changes pending, per `--check`), and the
   target tree hashes identically before and after.
2. `apply` twice: the second run performs zero writes and reports "up to date"
   (asserted by counting `write` events in `--json` output).
3. Every overwritten file has a restorable backup; `backup restore` reproduces
   the exact previous bytes and mode.
4. Third-party modification triggers conflict, exit 3, and no write occurs
   without `--force`/`--keep`.
5. Windows: on a non-Developer-Mode runner, `link = "symlink"` falls back per
   policy and `doctor` explains why; `kind = "tree"` uses a junction and the
   contents are readable and editable.
6. Windows: a 300-character target path is created and re-read on a
   long-path-enabled runner; a clear error names the limit when disabled.
7. Templates: `work` and `personal` profiles render different `email` values
   from one source; OS conditionals produce Windows-only and Linux-only content.
8. Packages: absent `winget`/`scoop` yields exit 0 with warnings when
   `strict_packages = false`, exit 4 when `true`; `--skip-packages` never probes.
9. `apply --dry-run` does not execute any package manager (asserted via a fake
   execer that fails on any invocation).

**Risks**: Windows file locking/AV interference; symmetric-difference drift
detection on copied trees (per-file hashes, not directory mtimes — documented);
apt sudo in non-interactive contexts.

### M4 — Hardening, integration tests, CI, distribution

**Scope**

- `testcontainers-go` Linux suites (Ubuntu/Debian/Fedora-negative) and the
  "install a real apt package from a local repo" scenario.
- Windows GitHub Actions suites: symlink matrix (dev mode on/off), junction,
  copy, long paths, `%APPDATA%` redirection, PowerShell profile discovery,
  package manager missing/broken cases.
- Full cross-compile matrix + goreleaser + cosign + SBOM + winget/scoop
  publishing + install docs.
- Performance pass: `apply` plan for 500 entries under 1s warm; scan under 2s.
- Documentation: manifest reference, Windows guide, troubleshooting, ADRs.
- Security review: gitleaks in CI, path-traversal tests, fuzz campaigns.

**Acceptance criteria**

1. CI green on Linux and Windows for amd64 and arm64 build targets (Windows
   arm64 runtime coverage uses `windows-11-arm` where available; otherwise build
   + QEMU-less unit coverage is the documented gap).
2. Integration suites pass 10 consecutive runs without flakes (flaky tests are
   quarantined, not retried silently).
3. Release artifacts: 4 archives (linux/windows × amd64/arm64), checksums,
   signatures, SBOMs, and no darwin artifact. `dotctl version` inside the
   released Linux binary reports the tag and commit.
4. `winget install dotctl` and `scoop install dotctl` work from the published
   manifests on a clean runner.
5. `dotctl doctor` accurately reports all capability and PM conditions on a
   stock `windows-latest` image (verified by a snapshot test on its JSON output).
6. Fuzzing finds no panics in 10-minute campaigns per target.
7. Docs build and every flag in `--help` appears in the reference.

**Windows-specific risks (called out explicitly)**

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Symlink creation needs Developer Mode or elevation | `link = "symlink"` silently degrades or fails | Probe `CreateSymbolicLinkW` with `ALLOW_UNPRIVILEGED_CREATE`; default `copy`; junction for trees; explicit `doctor` remediation. Tests run with dev mode both enabled and disabled. |
| `MAX_PATH` 260 limit | deep editor configs and long profile paths fail with confusing errors | `longPathAware` manifest + `\\?\` prefixing above 240 chars; validation-time length check with actionable message; CI test at 300 chars. |
| Package manager CLI drift (winget flags, scoop buckets, choco admin) | installs fail or prompt interactively | Version-gated flags, argv-only invocation, `--disable-interactivity`/`--silent`, availability states (`CLIMissing`, `NeedsSetup`, `NeedsPrivilege`), fake-CLI tests, real-CLI smoke tests on `windows-latest`. |
| winget absent (Server/LTSC/Store alias disabled) | package step hard-fails | `CLIMissing` is a warning by default; `strict_packages` opt-in; remediation text. |
| scoop requires PowerShell and a bucket | `NeedsSetup` loops | Preflight bucket/execution-policy probe; print exact `scoop bucket add main` remediation; never auto-elevate. |
| AV/indexer file locks and `ERROR_SHARING_VIOLATION` | intermittent apply failures | Bounded retry with jitter, clear error naming the file, tests that deliberately hold a handle open. |
| arm64 Windows runner scarcity | coverage gap for arm64 runtime behaviour | Compile-matrix always covers arm64; runtime coverage added when `windows-11-arm` is stable; documented as an accepted gap. |
| Path case-insensitivity and redirects (`%APPDATA%` on a share) | duplicate targets, wrong paths | case-folded `path.Key()` collision checks; known-folder resolution fallback; tests with a redirected env dir. |
| Unsigned binaries blocked by SmartScreen | user friction | Sign in M4 where a certificate exists; document "More info → Run anyway" until then. |

---

## 14. Operational Details

- **Logging**: `slog` text handler on TTY (`time`, `level`, `msg`, key fields),
  JSON handler with `--json`; `--verbose` (debug) / `--quiet` (warn only).
  Secret values are never logged; the redaction handler is always installed.
- **Errors**: wrapped with `%w`, user-facing text on one line, cause in verbose
  mode; a `Hint` field for remediation ("run `dotctl doctor`"). No stack traces
  in normal output.
- **Telemetry**: none. No network calls except the package managers the user
  configures, and `--offline` disables even those probes (returns `Broken`).
- **Performance budgets**: binary < 20 MiB stripped; `status` on 1k entries
  < 300 ms warm; `apply --dry-run` < 1 s for 500 entries; no unbounded
  goroutines; scan capped at `runtime.NumCPU()` workers.
- **Compatibility**: state file carries `version`; migrations are one-way with a
  backup first; manifest `schema` is checked before resolution.

## 15. Future Work

- `dnf`/`pacman`/`zypper` adapters (Linux beyond Debian family).
- Native WSL management (run dotctl inside the distro via `\\wsl.localhost` or
  WSL interop) instead of read-only detection.
- `dotctl watch` (inotify/`ReadDirectoryChangesW`) for live apply.
- Encrypted per-file secrets with git-crypt-style filters.
- Multi-machine fleet sync (out of scope for 1.0).
- Plugin ABI for third-party package managers (`pkg/dotctl` is the seam).

## 16. References

- chezmoi architecture (the `System`/`DryRunSystem` decorator pattern this
  design follows): <https://www.chezmoi.io/developer-guide/architecture/>
- chezmoi `docs/ARCHITECTURE.md` (source-state/target-state model):
  <https://github.com/twpayne/chezmoi/blob/v2.0.12/docs/ARCHITECTURE.md>
- age specification: <https://age-encryption.org/v1>
- `filippo.io/age` Go reference implementation: <https://pkg.go.dev/filippo.io/age>
- Go build constraints (`//go:build`): <https://pkg.go.dev/cmd/go#hdr-Build_constraints>
- Windows long paths: <https://learn.microsoft.com/windows/win32/fileio/maximum-file-path-limitation>
- Windows symlinks and Developer Mode:
  <https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-createsymboliclinkw>
- `testcontainers-go`: <https://golang.testcontainers.org/>
- GoReleaser: <https://goreleaser.com/>
