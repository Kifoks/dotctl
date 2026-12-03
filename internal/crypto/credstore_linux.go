//go:build linux

package crypto

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// secretToolStore uses the libsecret command-line helper, which talks to the
// Secret Service over D-Bus. Distributions that ship libsecret-1 provide it.
type secretToolStore struct {
	path string
}

func defaultCredStore() CredStore {
	p, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil
	}
	return &secretToolStore{path: p}
}

// Name implements CredStore.
func (*secretToolStore) Name() string { return "Secret Service (secret-tool)" }

func attributes(service, account string) []string {
	return []string{"service", service, "account", account}
}

// Get implements CredStore.
func (s *secretToolStore) Get(ctx context.Context, service, account string) (string, error) {
	args := append([]string{"lookup"}, attributes(service, account)...)
	out, err := exec.CommandContext(ctx, s.path, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return "", ErrCredentialNotFound
		}
		return "", fmt.Errorf("keyring: secret-tool lookup: %w", err)
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// Set implements CredStore.
func (s *secretToolStore) Set(ctx context.Context, service, account, secret string) error {
	label := "dotctl " + service + "/" + account
	args := append([]string{"store", "--label", label}, attributes(service, account)...)
	cmd := exec.CommandContext(ctx, s.path, args...)
	cmd.Stdin = strings.NewReader(secret)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("keyring: secret-tool store: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Delete implements CredStore.
func (s *secretToolStore) Delete(ctx context.Context, service, account string) error {
	args := append([]string{"clear"}, attributes(service, account)...)
	if out, err := exec.CommandContext(ctx, s.path, args...).CombinedOutput(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return ErrCredentialNotFound
		}
		return fmt.Errorf("keyring: secret-tool clear: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
