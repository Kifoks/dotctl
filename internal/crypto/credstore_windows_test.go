//go:build windows

package crypto

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestWindowsCredStoreRoundTrip exercises the real Credential Manager calls.
// The entry is scoped to a unique service name and removed before the test
// returns, so it does not disturb a user's dotctl identity.
func TestWindowsCredStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	store := windowsCredStore{}
	service := fmt.Sprintf("dotctl-test-%d", time.Now().UnixNano())
	account := "roundtrip"
	const secret = "AGE-SECRET-KEY-1TESTVALUE"

	if err := store.Set(ctx, service, account, secret); err != nil {
		t.Fatalf("Set: %v", err)
	}
	defer func() {
		if err := store.Delete(ctx, service, account); err != nil && !errors.Is(err, ErrCredentialNotFound) {
			t.Errorf("cleanup Delete: %v", err)
		}
	}()

	got, err := store.Get(ctx, service, account)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != secret {
		t.Fatalf("secret = %q, want %q", got, secret)
	}

	if err := store.Delete(ctx, service, account); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(ctx, service, account); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrCredentialNotFound", err)
	}
}
