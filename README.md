# dotctl

**dotctl copies your settings to every computer you use, and installs your
programs, from one file you keep in git.**

That is the whole idea. One list. Many computers. No clicking around.

> Status: early but working. Linux and Windows only. No macOS. No Homebrew.

---

## The problem, in plain words

Every computer has settings files. Your shell settings. Your git name. Your
editor settings. They live in hidden files like `.gitconfig` and `.bashrc`.

On computer A you set everything up. On computer B you have to do it again. Then
again on computer C. And you forget which ones you changed.

dotctl fixes that:

1. You write down **what you want** in a file called `manifest.toml`.
2. You put that file in a git repo (your "dotfiles repo").
3. On any computer you run `dotctl apply`. dotctl makes the computer match the
   list. Every time. Only changes what is wrong.

Think of it like a recipe. The recipe is in git. `dotctl apply` is the cook.

---

## What dotctl can do

| It can... | How |
| --- | --- |
| Find your settings for you | `dotctl scan` looks in the usual places and writes the list |
| Copy settings into place | `dotctl apply` |
| Show changes before doing anything | `dotctl apply --dry-run` prints a diff |
| Keep backups before overwriting | automatic, stored in your dotctl state folder |
| Keep secrets in a public repo | encrypts them with [age](https://age-encryption.org) |
| Install programs | apt, cargo, npm (Linux); winget, scoop, choco, cargo, npm (Windows) |
| Use different settings at work and at home | profiles |
| Fill in values per computer | tiny template engine |
| Check the list before using it | `dotctl validate` reports every problem, with line numbers |
| Tab-complete everything | `dotctl completion bash\|zsh\|fish\|powershell` |
| Watch long operations | progress bars for `apply`, `scan`, and package installs |

It does **not**:

- work on macOS or FreeBSD,
- sync between computers by itself (git does that),
- have a GUI,
- manage system services or daemons.

---

## What it looks like

dotctl is meant to be read, not just run. Status is a table, diffs are
color-coded, `apply` shows a summary before touching anything, and `doctor`
explains the machine in plain language.

**`dotctl status`** — every entry, its target, and whether it is in sync:

![dotctl status](docs/assets/status.svg)

**`dotctl diff`** — bold file headings, bright green additions, bright red
removals, dim context:

![dotctl diff](docs/assets/diff.svg)

**`dotctl apply`** — a pending-change table plus a real yes/no prompt:

![dotctl apply](docs/assets/apply.svg)

**`dotctl doctor`** — environment, capabilities, package managers, manifest,
and state as separate check tables:

![dotctl doctor](docs/assets/doctor.svg)

Long operations show a progress bar with the current item
(`Applying: ~/.gitconfig`). Bars are only drawn on an interactive terminal;
`--quiet`, `--json`, and piping all disable them.

Colors, icons, borders, and animation are only used when stdout is a terminal.
`--no-color`, `NO_COLOR=1`, `--json`, and any pipe or redirect all get clean,
script-friendly output. That means this stays safe:

```sh
dotctl diff > changes.diff
dotctl status --json | jq .changed
```

---

## Install

You can either download a pre-built binary or build it from source.

### Option 1: Pre-built binaries (Recommended)

Download the latest `.zip` (for Windows) or `.zip`/`.tar.gz` (for Linux) archive from the [Releases page](https://github.com/Kifoks/dotctl/releases). The current release is **1.2.0-beta**. Extract the executable and place it somewhere in your `PATH`.

> **Note:** The Windows binary is not signed with a commercial certificate. Windows SmartScreen may show a warning. Click **"More info"** and then **"Run anyway"**. Releases include `checksums.txt`, a cosign signature and certificate, and SBOMs; verify the SHA-256 before running.

### Option 2: Build from source

You need Go **1.26 or newer** to build it.

**Linux or Windows, one command build:**

```sh
git clone https://github.com/Kifoks/dotctl.git
cd dotctl
go build -o dotctl ./cmd/dotctl
```

On Windows the file is `dotctl.exe`.

**All four supported targets at once** (Linux/Windows × amd64/arm64):

```sh
make cross
```

The result is in `.dist/`. The binary is static. It needs nothing else installed
to run.

---

## Five-minute start

### 1. Make a repo folder

```sh
mkdir ~/dotfiles
cd ~/dotfiles
```

### 2. Create the skeleton

```sh
dotctl init
```

This creates:

- `manifest.toml` — your list
- `.gitignore` — so secret keys never land in git
- an age key — your secret key for decrypting secrets

This is a bare skeleton: it does not manage any files yet. You need to run
`dotctl scan` (or `dotctl add`) before `dotctl apply` has something to do.

### 3. Look at what dotctl found

```sh
dotctl scan --review
```

Nothing is written yet. This prints a diff of the `manifest.toml` dotctl *would*
write. Read it. Delete lines you do not want.

### 4. Write the list and adopt the files

```sh
dotctl scan --write --adopt
```

This backs up the old manifest, writes the new one, and copies each discovered
file into the repository folder the manifest suggests. Then it replaces the
original with a link to the repo (or an overwritten copy when symlinks are
unavailable or `link_strategy = "copy"`). Every original is saved under
`.dotctl/backups` first, and an existing repository file is never overwritten
unless you add `--force`.

For example, `~/.gitconfig` becomes `git/gitconfig` in the repo, and
`~/.gitconfig` links to it.

If you prefer to review before anything is copied, run `dotctl scan --write`
first (manifest only), then adopt files one at a time:

```sh
dotctl add ~/.gitconfig          # copy it and add a [[dotfiles]] entry
dotctl add ~/.npmrc --encrypt    # store it as age ciphertext
```

> `scan --adopt` handles regular discovered files. Encrypted, templated, and
> directory-tree entries are reported and left for `dotctl add` or manual setup.

### 5. Check the list

```sh
dotctl validate
```

This reads the manifest, expands every target, checks profile references,
duplicate targets, and template syntax, and prints every problem it finds with a
line number. It changes nothing. Exit code `0` means valid, `1` means problems.

### 6. Preview the result

```sh
dotctl apply --dry-run
```

Read the diff. It shows exactly what would change. Nothing has changed yet.
`dotctl diff` does the same thing and shows up in tab-completion.

### 7. Do it

```sh
dotctl apply
```

The first apply has no state to compare against, so dotctl automatically shows
the same preview a dry run would, then asks before writing anything. Answer
`Y` (the default), or pass `--yes` for unattended first runs.

dotctl backs up anything it replaces, writes the files, and remembers what it
did in a small state file.

### 8. Check it is stable

```sh
dotctl apply
```

This second run should say `Already up to date.` That is idempotency: running it
twice is the same as running it once.

---

## Your first `manifest.toml`

Every line below is a piece of the list. Comments explain each part.

```toml
# The version of the manifest format. Always 1 for now.
schema = 1

# Which profile is active unless you say otherwise.
default_profile = "personal"

# Global behaviour.
[settings]
link_strategy = "copy"   # symlink | hardlink | copy | auto
backup_keep = 10         # how many backup snapshots to keep

# One block per file (or folder) you want dotctl to manage.
[[dotfiles]]
id = "gitconfig"                          # a name you choose
source = "git/gitconfig.tmpl"             # file inside the repo
target = "${HOME}/.gitconfig"             # where it goes on the computer
templated = true                          # fill in {{ variables }}
mode = "0644"                             # file permissions
tags = ["git"]                            # optional label

[[dotfiles]]
id = "bashrc"
source = "shell/bashrc"
target = "${HOME}/.bashrc"
mode = "0600"

# Programs to install, grouped by package manager.
[packages.apt]
packages = ["git", "ripgrep", "neovim"]

[packages.winget]
packages = ["Git.Git", "Microsoft.VisualStudioCode"]

# Profiles let one machine differ from another.
[profiles.personal]
variables = { email = "me@example.com", editor = "nvim" }

[profiles.work]
extends = "personal"
variables = { email = "me@company.example", editor = "code" }
```

Run `dotctl apply --profile work` to use the work profile for one run. Run
`dotctl profile use work` to make it the default.

### Things you can write in `target`

| You write | dotctl understands |
| --- | --- |
| `~/.gitconfig` | your home folder |
| `${HOME}/.gitconfig` | the same thing on Linux |
| `${USERPROFILE}/.gitconfig` | the same thing on Windows |
| `${APPDATA}/Code/User/settings.json` | the Windows roaming app folder |
| `/absolute/path` | exactly that path |

Paths are resolved strictly for Linux and Windows. macOS is not supported.

---

## Commands

| Command | What it does | Safe? |
| --- | --- | --- |
| `dotctl init` | Makes a repo skeleton, `.gitignore`, and a key | yes |
| `dotctl scan` | Finds configs and package managers | yes, reads only |
| `dotctl scan --review` | Shows the manifest diff | yes |
| `dotctl scan --write` | Writes the manifest (backs up the old one) | yes |
| `dotctl scan --write --adopt` | Also copies files into the repo and links them back (`--adopt` implies `--write`) | careful (writes to system) |
| `dotctl apply --dry-run` | Shows what would change | yes, writes nothing |
| `dotctl diff` | Same as `apply --dry-run` | yes |
| `dotctl validate` | Checks `manifest.toml` and reports every problem at once | yes, reads only |
| `dotctl apply` | Changes the computer to match the list | use preview first |
| `dotctl apply --adopt-missing` | Copies a missing repo source from its system file, then applies | writes the repo |
| `dotctl apply --check` | Exits 1 when changes are pending (for scripts) | yes |
| `dotctl status` | Says what is out of date | yes |
| `dotctl doctor` | Checks the machine: paths, links, package managers, keys, git | yes |
| `dotctl edit <id>` | Opens one entry's repo source in `$VISUAL`/`$EDITOR`; `--apply` previews and applies it | edits the repo |
| `dotctl manifest validate` | Older fail-fast manifest check | yes |
| `dotctl manifest fmt` | Rewrites `manifest.toml` in tidy order | yes |
| `dotctl manifest migrate` | Upgrades `manifest.toml` to the current schema (keeps a `.bak`) | rewrites the manifest |
| `dotctl profile list` / `use` | Shows or switches profiles | yes |
| `dotctl backup list` / `restore` / `prune` | Manages backups | yes |
| `dotctl secret ...` | Makes keys, encrypts files, edits the vault | careful |
| `dotctl completion bash\|zsh\|fish\|powershell` | Shell tab-completion | yes |

Useful flags:

- `--repo PATH` — the repo folder, when you are not standing in it.
- `--profile NAME` — use a profile for one run.
- `--json` — machine-readable output (no colors, no tables, no prompts).
- `--no-color` — plain output even on a terminal (also honours `NO_COLOR`).
- `--force` — overwrite files that somebody else changed.
- `--keep` — leave those files alone instead.
- `--offline` — never run package manager commands.
- `--yes` — answer "yes" to every confirmation (including the first-apply preview).
- `-v` / `-q` — more or less output. `-vv` adds the wrapped error chain; `-vvv`
  also prints a stack trace.

Progress bars appear only on an interactive terminal. `--quiet`, `--json`, and
pipes or redirects turn them off automatically, so CI output stays clean.

Exit codes: `0` fine, `1` failed, `2` bad usage or manifest, `3` conflict,
`4` some packages failed (only when `strict_packages = true`), `5` secret or key
problem, `6` unsupported system.

---

## Secrets: a locked box inside your public repo

Your repo is public. Your Wi-Fi password is not. So dotctl puts secrets in a
locked box:

- the box on disk is encrypted with **age** (keys + ChaCha20-Poly1305),
- git only ever sees the locked box,
- the key that opens it never goes into git.

### A whole encrypted file

```toml
[[dotfiles]]
id = "npmrc"
source = "secrets/npmrc.age"     # encrypted in the repo
target = "${HOME}/.npmrc"
encrypted = true
mode = "0600"
```

```sh
dotctl secret encrypt secrets/npmrc.plain --out secrets/npmrc.age
dotctl apply --dry-run      # dotctl decrypts in memory, shows the diff
```

### A named secret, used inside a template

```toml
[secrets]
identity_file = "${HOME}/.config/dotctl/age.key"   # Windows: ${APPDATA}/dotctl/age.key
vault = "secrets/vault.age"
recipients = ["age1...your public key..."]

[[secrets.refs]]
name = "github_token"
```

```sh
printf %s "$GITHUB_TOKEN" | dotctl secret add github_token --stdin
dotctl secret list
```

Use `--value-file PATH` to read the secret from a file instead. `--value` still
works for backward compatibility, but it exposes the secret in the process list
and shell history.

In a template:

```text
machine github.com
  password {{ secret "github_token" }}
```

### Passphrase instead of a key file

```toml
[secrets]
passphrase = true
```

Then export `DOTCTL_AGE_PASSWORD` before running dotctl. Without it, dotctl
prompts on an interactive terminal (input is not echoed). Non-interactive runs
such as scripts and CI must set the variable.

### Keeping the key in the OS keyring

```sh
dotctl secret keygen --keyring
```

This stores the private identity in Windows Credential Manager or, on Linux,
the Secret Service through `secret-tool` (from `libsecret`). Later runs find it
automatically; set `DOTCTL_AGE_KEY` or `identity_file` only when you prefer a
file or an environment variable.

### Rules that keep you safe

- Never commit `*.age.key`. `.gitignore` already covers it.
- On Linux the key must be mode `0600` or dotctl refuses to use it.
- Backups contain whatever dotctl replaced, including files rendered from secrets.
  Treat the state folder as sensitive: it is not encrypted. If you don't manage
  secrets, you don't need to worry about this.
- dotctl cannot protect you from a machine that is already compromised.

---

## How dotctl keeps you from making a mess

**Preview first.** `apply --dry-run` goes through the same code path as a real
apply, but every write lands in a fake filesystem layer that only records
changes. Nothing on disk moves.

**Backups.** Before dotctl replaces a file it saves the old bytes in a
content-addressed store. `dotctl backup list` shows snapshots.
`dotctl backup restore <id>` puts them back.

**Drift detection.** dotctl remembers a fingerprint of every file it wrote. If
somebody else edits that file later, dotctl says so and stops:

```text
conflict: ~/.gitconfig: modified by a third party since dotctl wrote it
```

Then you choose: `--force` to overwrite, `--keep` to keep your edit.

**Idempotency.** Same content, same mode, same link → no work, no backup, no
noise.

---

## Windows stuff you should know

Windows is not Linux with a different wallpaper. dotctl handles the differences:

| Thing | What dotctl does |
| --- | --- |
| `%APPDATA%` / `%LOCALAPPDATA%` | Resolves them properly, even when redirected |
| Backslash paths | Normalizes to `C:/Users/you/...` internally |
| 260-character path limit | Prefixes long paths with `\\?\` and warns in `doctor` |
| Symlinks need Developer Mode | Default is **copy**; directory trees use a **junction** (no admin needed) |
| `$PROFILE` | Finds PowerShell 7 and Windows PowerShell profiles in the Documents folder |
| Winget/Scoop missing | Reports `cli-missing` with a hint, never crashes |
| Case-insensitive names | Two entries pointing at the same path are rejected |

Linux links default to symlinks, because Linux allows them without ceremony.

`dotctl doctor` prints every one of these facts for your machine.

---

## Where things live

dotctl keeps its memory (not your dotfiles) in:

- **Linux:** `~/.local/state/dotctl/` (`state.json`, backups)
- **Windows:** `%LOCALAPPDATA%\dotctl\` (`state.json`, backups)

Config-ish things such as the age key:

- **Linux:** `~/.config/dotctl/`
- **Windows:** `%APPDATA%\dotctl\`

Override the state folder with `--state-dir` or `manifest.toml`'s `[paths]`.

---

## Troubleshooting

**Windows SmartScreen says "Unknown publisher" / "Windows protected your PC".**
Because this is a free, open-source project, the executable is not signed with a paid commercial certificate. When you download `dotctl.exe`, click **"More info"** and then **"Run anyway"**. You can also verify the file's SHA-256 checksum against the one provided in the release notes.

**"0 of 0 entries need changes" and nothing happens.**
The manifest lists no `[[dotfiles]]` entries, so `apply` had nothing to compare.
This happens after `init` creates a bare skeleton, or after `init --force`
replaces a scanned manifest (the old file is kept as `manifest.toml.bak`). Run
`dotctl scan --write --adopt` to discover and adopt files, or `dotctl add <file>`
one at a time.

**A manifest names a repository source that does not exist yet.**
`dotctl apply` stops with `Source file missing in repo` instead of reporting
"already up to date". Copy the system file into the repo with:

```sh
dotctl apply --adopt-missing
```

That only copies regular files from the system into the repository; encrypted,
templated, and tree sources must be restored or re-added.

**"Already up to date" but I want to redo it.**
Delete the target file and run apply again, or run `dotctl backup restore <id>`.

**"Already up to date" even though a target file differs.**
Run `dotctl apply --dry-run -vv`. Every plan entry logs the absolute source and
target paths plus both SHA-256 hashes (`apply: compare source and target`), so
you can see what was compared. Plan always hashes the real files on disk; the
state file is only used to report drift. If an entry does not appear at all,
check that the profile selected it (`enabled`, `profiles`, dotfile include
globs) and that the target expands to the path you edited.

**Windows says it cannot make a symlink.**
Turn on Developer Mode, or use `link_strategy = "copy"` (the default). `doctor`
explains which is available.

**A package manager is missing.**
That is not a crash. `dotctl apply` prints `cli-missing` with a hint and keeps
going. Set `strict_packages = true` if you want it to fail instead.

**"state lock held".**
Another dotctl is running. Wait for it, then retry.

**"drift" / "conflict".**
Something edited a managed file after dotctl wrote it. `--force` overwrites,
`--keep` preserves your edit.

**I edited `manifest.toml` by hand and broke it.**
`dotctl validate` names every bad field and line it can find. TOML is picky
about quotes and table order. The older `dotctl manifest validate` still works
but stops at the first error; prefer `dotctl validate`.

**A command failed and the message is not enough to fix it.**
Every error follows `dotctl: <command>: <what failed>: <why> (hint: <next step>)`.
Rerun with `-vv` to print the wrapped error chain, or `-vvv` to include a stack
trace.

## Safety and disclaimer

**dotctl modifies and replaces files on your system.** It is beta software.
Before using it:

- **Make your own backups first.** dotctl keeps its own backups, but they live
  in the same state folder and are not a substitute for a real backup.
- **Run `dotctl apply --dry-run`** (or `dotctl diff`) and read the output
  before every real apply.
- **Do not point it at system files** (`/etc`, `C:\\Windows`, registry, etc.).
  dotctl is meant for your user config, not the operating system.
- **Do not use it on a machine you cannot afford to reimage** until you trust
  it.

dotctl is released under the MIT license, **as is, without warranty of any
kind**. The author is not liable for data loss, broken configurations, or any
other damage caused by using this tool. If you need guarantees, review the
code and test it in a disposable environment first.

If you are under 18, ask a parent or guardian before running tools that
change system files.

---

```
cmd/dotctl          the program entry point
internal/cli        commands and wiring (presentation in output.go)
internal/tui        colors, tables, spinners, and interactive prompts
internal/manifest   schema, validation, profiles, OS overlays
internal/path       safe path handling for both OSes
internal/fs         filesystem layer + fake layer for dry runs
internal/platform   OS detection, shell/editor/SSH discovery
internal/scan       detectors that build the manifest
internal/apply      plan, diff, backup, state, link strategies
internal/crypto     age encryption and the vault
internal/template   small template engine
internal/pkgmgr     package manager adapters
pkg/dotctl          small stable API for embedding
docs/assets         static UX previews used by this README
```

Design details: [ARCHITECTURE.md](ARCHITECTURE.md).
What is done and what is missing: [STATUS.md](STATUS.md).

---

## Development

```sh
go test ./...        # unit tests
go vet ./...         # static checks
make cross           # four target binaries
```

The test suite covers path and manifest handling, dry-run isolation, apply and
backups, crypto, templates, scan merging, and package adapters.

---

## Who this is for

People who:

- keep dotfiles in git,
- use both Linux and Windows,
- want one command instead of a pile of `cp` and `ln -s`,
- want secrets safe in a public repo,
- do not want to learn a new language to manage their config.
