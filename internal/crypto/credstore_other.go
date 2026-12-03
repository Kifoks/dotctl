//go:build !windows && !linux

package crypto

// defaultCredStore reports that this platform has no supported OS keyring.
// dotctl still supports identity files, environment variables, and an
// interactive passphrase here.
func defaultCredStore() CredStore { return nil }
