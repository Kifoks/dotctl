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
| `[[scripts]]` gated behind `--allow-scripts` | done (not yet e2e tested) |

## M4 - hardening and distribution

| Item | State |
| --- | --- |
| Unit tests (path, fs, dry-run, manifest, apply, backups, crypto, template, scan) | done |
| Cross-compile linux/windows amd64/arm64 | done (`make cross`) |
| CI workflow (lint, test, cross-compile) | added, not yet run on GitHub |
| Goreleaser config | added, not yet run |
| `testcontainers-go` Linux integration suite | not implemented |
| `windows-latest` integration matrix (symlink on/off, long paths) | not implemented |
| Windows `rsrc.syso` with `longPathAware` + `asInvoker` | not implemented (build step documented) |
| Authenticode / cosign signing, winget + scoop publishing | not implemented |
| interactive password prompt, keyring backends | not implemented |
| `edit` command, `manifest migrate` | not implemented |
| Golden testdata trees (`testdata/golden`) and `testscript` suites | not implemented |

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
  age has no textual scrypt *recipient*, so there is nothing to store.
- The vault plaintext is a flat TOML map (`token = "..."`), not nested tables.
- `--dry-run` opens `state.json` read-only (no lock) so drift is still reported.
- Identity-file permission checks are skipped on Windows because Go reports
  mode `0666` for every file there; the profile ACL is inherited instead.
