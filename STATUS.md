# dotctl implementation status

Companion to [ARCHITECTURE.md](ARCHITECTURE.md). "Done" means implemented and
covered by tests; "verified" additionally means exercised end-to-end with a real
binary on Windows 11 (amd64).

## M1 - skeleton and foundations

| Item | State |
| --- | --- |
| Cobra command tree, flags, exit-code mapping | done |
| `internal/path` (typed paths, expansion, per-OS keys) | done, tested |
| `internal/fs` (FS, RealFS, capability probes, atomic writes) | done |
| `DryRunFS` decorator with read overlay and change log | done, tested |
| `memfs` test filesystem | done |
| `internal/platform` Linux + Windows + unsupported stub | done |
| Manifest load/validate/encode (schema 1, strict fields) | done, tested |
| `init`, `manifest fmt`, `manifest validate`, `version`, `completion` | done |
| `dotctl validate` (aggregated errors, line refs, path/template checks) | done, tested |
| `init --force` keeps the replaced manifest as `manifest.toml.bak` | done, tested |
| `init` identity path: OS-native placeholder for `age.key` (`${APPDATA}` on Windows, `${HOME}` on Linux), cross-OS expansion aliases | done, tested |
| State store (`state.json`, flock, atomic write) | done |
| Time-based `--dry-run` wrapping of every mutation | done, tested |

## M2 - scan and secrets

| Item | State |
| --- | --- |
| Detectors: git, shell, editor, SSH, Windows Terminal, WSL | done |
| Ignore globs, dedup, stable source mapping | done |
| Manifest merge (never deletes, never rewrites user choices) | done, tested |
| `scan` / `--write` / `--review` / `--json` | done, verified |
| `scan --write --adopt` (copy into repo, backup originals, link/replace; `--adopt` implies `--write`) | done, tested |
| age engine (armor, X25519, scrypt passphrase) | done, tested |
| Vault (encrypted TOML), `secret keygen/add/list/encrypt/decrypt` | done, verified |
| `secret rekey` (vault + all `.age` files, atomic temp+rename) | done, tested |
| SSH private keys opt-in, proposed encrypted | done |
| `.gitignore` generation, BOM tolerance | done |

## M3 - apply, templates, packages

| Item | State |
| --- | --- |
| Planner + unified diff (line LCS, binary detection); plan hashes real source/target bytes, state is used only for drift | done, tested |
| Missing repo source: explicit `Source file missing in repo` error, `apply --adopt-missing` imports system file | done, tested |
| Empty manifest (no `[[dotfiles]]`): `apply` warns with the next step instead of "0 of 0 entries need changes" | done, tested |
| Idempotent apply (content/mode/link comparison) | done, tested, verified |
| Backup snapshots (content-addressed blobs, restore, prune) | done, tested, verified |
| Drift detection against `state.json` (exit 3, `--force`/`--keep`) | done, verified |
| Link strategies: symlink, hardlink, copy, Windows junction | done, junction verified |
| Template engine (OS conditionals, vars, secrets, partials) | done, tested |
| Profiles (`extends`, variables, tag/glob filters, package additions) | done, tested |
| Package adapters apt/cargo/npm/winget/scoop(+choco) | done |
| Availability model (`CLIMissing`, `UnsupportedOS`, `Broken`, …) | done |
| `status`, `doctor`, `backup`, `profile` commands | done |
| `add` (adopt a local file, `--encrypt`/`--template`, idempotent) | done, tested |
| `[[scripts]]` gated behind `--allow-scripts` | done, tested (e2e, run_onchange) |

## M4 - hardening and distribution

| Item | State |
| --- | --- |
| Unit tests (path, fs, dry-run, manifest, apply, backups, crypto, template, scan) | done |
| Cross-compile linux/windows amd64/arm64 | done (`make cross`) |
| CI workflow (lint, test, cross-compile) | green on GitHub (linux + windows, testscript, Windows integration, gitleaks) |
| Release workflow (goreleaser, cosign, SBOM, winget/scoop) | released `v1.2.0-beta`: 4 targets (Linux/Windows × amd64/arm64), checksums, cosign signature/certificate, SBOMs; winget/scoop publish when tokens are configured |
| `testcontainers-go` Linux integration suite | done (Ubuntu 22.04/24.04, Debian 12; skips without Docker) |
| `windows-latest` integration matrix (symlink on/off, long paths) | long paths + real-FS link strategies done; symlink-disabled path needs a non-admin/self-hosted runner |
| Windows `rsrc.syso` with `longPathAware` + `asInvoker` | done (`internal/rsrcgen`, committed amd64/arm64 `.syso`, tested in the linked binary) |
| Authenticode / cosign signing, winget + scoop publishing | configured (cosign keyless, winget/scoop skip without tokens); first publish pending |
| interactive password prompt, keyring backends | done, tested (Windows Credential Manager, Secret Service via `secret-tool`) |
| `edit` command, `manifest migrate` | done, tested |
| Golden testdata trees (`testdata/golden`) and `testscript` suites | done (manifest + diff goldens, four command-level scripts) |

## M5 - terminal UX

| Item | State |
| --- | --- |
| `internal/tui` style set (semantic colors, icons, badges, borders) | done, tested |
| Lipgloss tables for `status`, `scan`, `doctor`, `profile list`, `backup list` | done, tested |
| Styled diff renderer (file headers, green additions, red removals, dim context) | done, tested |
| Spinner for `scan` and package installation (bubbles + bubbletea) | done |
| `apply` pending-change summary and huh confirmation prompt | done |
| Plain fallback for `--no-color`, `NO_COLOR`, `--json`, and non-TTY output | done, tested |
| `doctor --json` | added |
| `doctor`: Go runtime, git identity, state writability and lock, age engine | added, tested |
| Progress bars for `apply`, `scan`, package installs (TTY only, `--quiet`-aware) | added, tested |
| First-apply dry-run preview with `[Y/n]` confirmation | added, tested |
| Error format `dotctl: <command>: <what>: <why> (hint: ...)`, `-vv`/`-vvv` detail | added |
| `diff --json` / `apply --dry-run --json` | added |
| README UX previews (`docs/assets/*.svg`) | added |
| Screen-recorded GIFs for the README | not recorded yet |

## Known deviations from the design document

- The package manager **registry lives in `internal/pkgmgr/registry`**, not
  `internal/pkgmgr/registry.go`, to avoid an import cycle between the adapter
  interface and its implementations.
- Passphrase mode is `secrets.passphrase = true` plus `DOTCTL_AGE_PASSWORD`.
  When the variable is unset, an interactive terminal prompts without echo.
  age has no textual scrypt *recipient*, so there is nothing to store.
- The OS keyring stores only the age identity, under service `dotctl` and
  account `age-identity`. On Linux it is reached through `secret-tool`; when
  that binary is absent the keyring source is simply unavailable.
- The vault plaintext is a flat TOML map (`token = "..."`), not nested tables.
- `--dry-run` opens `state.json` read-only (no lock) so drift is still reported.
- Identity-file permission checks are skipped on Windows because Go reports
  mode `0666` for every file there; the profile ACL is inherited instead.
- The Windows resource object is produced by `internal/rsrcgen` instead of the
  external `rsrc` tool, so builds need no network or extra binary. The
  generated `.syso` files are checked in and verified in CI.
- `testscript` and `testcontainers-go` are test-only dependencies; the runtime
  binary does not link either.
