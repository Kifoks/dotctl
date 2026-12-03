# dotctl 1.2.0-beta

First public beta. One manifest, many computers — now with the hardening,
integration coverage and signed release pipeline the alpha series was missing.

## What's new since 1.1.0-alpha

### Features

- **`dotctl edit <id>`** — open an entry's repository source in `$VISUAL` or
  `$EDITOR`. Encrypted sources are decrypted to a private temporary file and
  re-encrypted on save; `--apply` previews and applies just that entry.
- **`dotctl manifest migrate`** — upgrades an older manifest to schema 1,
  folding the deprecated `profiles.*.vars` map into `variables`, keeping a
  `manifest.toml.bak`, and supporting `--dry-run`.
- **Interactive master password** — passphrase mode now prompts on a terminal
  with echo disabled when `DOTCTL_AGE_PASSWORD` is unset. Non-interactive runs
  still use the environment variable.
- **OS keyring identities** — Windows Credential Manager and the Linux Secret
  Service (through `secret-tool`) can hold the age identity. Store one with
  `dotctl secret keygen --keyring`.
- **`[[scripts]]` end-to-end** — `--allow-scripts` gating and `run_onchange`
  are covered by command-level tests.

### Fixes

- Unified diff hunk headers now count new-side context lines correctly.
- Previously ignored close, cleanup and writer errors are checked throughout.
- Windows long paths, hardlink replacement and directory snapshots keep their
  regression coverage.

### Hardening and distribution

- `testscript` command suites and golden files for manifest encoding and diff
  output.
- Windows integration tests on a real filesystem: paths over 260 characters,
  hardlinks, junction-backed trees, and symlinks where the runner permits them.
- Linux container suite across Ubuntu 22.04/24.04, Debian 12 and Fedora 41,
  including the "apt is unavailable" negative case.
- The Windows executable embeds an application manifest declaring
  `longPathAware` and `asInvoker`, generated reproducibly by
  `internal/rsrcgen`.
- CI now runs lint, tests, testscript, race tests, Windows integration,
  gitleaks, cross-builds and the container matrix on every pull request.
- Release archives are built by GoReleaser with checksums, cosign keyless
  signatures/certificates and SBOMs. winget and scoop manifests are generated
  and published when the corresponding repository tokens are configured.

## Platforms and archives

Linux and Windows, amd64 and arm64, one static binary each. No macOS.

| Platform | Archives |
| --- | --- |
| Windows amd64 | `dotctl_1.2.0-beta_windows_amd64.zip` (contains `dotctl.exe`) |
| Windows arm64 | `dotctl_1.2.0-beta_windows_arm64.zip` (contains `dotctl.exe`) |
| Linux amd64 | `dotctl_1.2.0-beta_linux_amd64.zip` and `.tar.gz` |
| Linux arm64 | `dotctl_1.2.0-beta_linux_arm64.zip` and `.tar.gz` |

Each release also carries `checksums.txt`, `checksums.txt.sig`,
`checksums.txt.pem`, and SBOM files.

## Verifying a download

```sh
sha256sum -c checksums.txt

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity-regexp 'https://github.com/Kifoks/dotctl/.github/workflows/release.yml@refs/tags/v1.2.0-beta' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
```

On Windows, `certutil -hashfile <file> SHA256` prints the hash to compare
against `checksums.txt`.

## Notes

- **Beta means test carefully.** Keep your own backups, run `dotctl diff` or
  `apply --dry-run` before every real apply, and do not point it at system
  paths.
- The Windows executable is **not Authenticode-signed**, so SmartScreen will
  warn — click **More info**, then **Run anyway**. The cosign signature covers
  the release artifacts in the repository, not the Windows trust prompt.
- winget and scoop installs are only available once the publishing tokens and
  target repositories are configured; otherwise use the release archives.
- `[[scripts]]` run only with `--allow-scripts`, and manifests remain trusted
  input.

**Try:**

```sh
dotctl init && dotctl scan --review && dotctl diff && dotctl apply
```
