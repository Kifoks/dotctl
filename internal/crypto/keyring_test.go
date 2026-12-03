package crypto

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeCredStore struct {
	secret string
	err    error
	gets   int
	name   string
}

func (f *fakeCredStore) Name() string {
	if f.name != "" {
		return f.name
	}
	return "fake keyring"
}

func (f *fakeCredStore) Get(context.Context, string, string) (string, error) {
	f.gets++
	if f.err != nil {
		return "", f.err
	}
	if f.secret == "" {
		return "", ErrCredentialNotFound
	}
	return f.secret, nil
}

func (f *fakeCredStore) Set(context.Context, string, string, string) error { return nil }
func (f *fakeCredStore) Delete(context.Context, string, string) error      { return nil }

func noEnv(string) (string, bool) { return "", false }

func TestKeyringReadsIdentityFromOSStore(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeCredStore{secret: key.Identity}
	ids, err := (&Keyring{CredStore: store, LookupEnv: noEnv}).Identities(context.Background(), nil)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("got %d identities, want 1", len(ids))
	}
	if got, ok := ids[0].(fmt.Stringer); !ok || got.String() != key.Identity {
		t.Fatalf("identity = %v, want %q", ids[0], key.Identity)
	}
}

func TestKeyringMissingEntryIsNotAnError(t *testing.T) {
	store := &fakeCredStore{}
	ids, err := (&Keyring{CredStore: store, LookupEnv: noEnv, Password: "pw"}).Identities(context.Background(), nil)
	if err != nil {
		t.Fatalf("Identities: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("got %d identities, want the passphrase identity", len(ids))
	}
	if store.gets != 1 {
		t.Fatalf("keyring queried %d times, want 1", store.gets)
	}
}

func TestKeyringDisabledSkipsStore(t *testing.T) {
	store := &fakeCredStore{secret: "AGE-SECRET-KEY-1...", err: errors.New("must not be called")}
	_, err := (&Keyring{CredStore: store, DisableKeyring: true, LookupEnv: noEnv}).Identities(context.Background(), nil)
	if err == nil {
		t.Fatal("expected ErrNoIdentities")
	}
	if !errors.Is(err, ErrNoIdentities) {
		t.Fatalf("err = %v, want ErrNoIdentities", err)
	}
	if store.gets != 0 {
		t.Fatalf("keyring queried %d times with DisableKeyring", store.gets)
	}
}

func TestKeyringReportsBackendFailure(t *testing.T) {
	store := &fakeCredStore{err: errors.New("backend exploded")}
	_, err := (&Keyring{CredStore: store, LookupEnv: noEnv}).Identities(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "backend exploded") {
		t.Fatalf("err = %v, want the backend error in the combined report", err)
	}
}
