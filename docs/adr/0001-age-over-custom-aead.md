# ADR-0001: age instead of a custom XChaCha20-Poly1305 construction

**Status:** accepted (2026-11-28)

## Context

dotctl must store secrets in a public repository. The brief allows either a
custom XChaCha20-Poly1305 construction or the age standard. The relevant risks
are key management, nonce handling, and the likelihood that a home-grown format
is misimplemented or unaudited.

## Decision

Use [age](https://age-encryption.org/v1) through `filippo.io/age`, with
X25519 recipients by default and age's native scrypt passphrase mode. No custom
AEAD, no custom file format, no GPG.

## Consequences

- Positive: audited reference implementation; authenticated encryption
  (ChaCha20-Poly1305) with a standard header; human-readable `age1…` recipients;
  ASCII armor makes ciphertext diffs reviewable; passphrase mode needs no new
  KDF parameters.
- Positive: the identity file format is the same one the `age` CLI reads, so
  recovery does not depend on dotctl.
- Negative: no textual scrypt *recipient*, so passphrase mode is expressed as
  `secrets.passphrase = true` and cannot share a file with X25519 recipients.
- Negative: one more dependency (`filippo.io/age`), which raises the minimum Go
  version to the version age requires (currently 1.26 via transitive modules).
- Rejected alternative: custom XChaCha20-Poly1305 would have required our own
  recipient serialization, nonce discipline, and KDF choice, with no external
  review.
