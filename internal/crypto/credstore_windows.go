//go:build windows

package crypto

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credTypeGeneric    = 1
	credPersistMachine = 2
	// credMaxBlob is CRED_MAX_CREDENTIAL_BLOB_SIZE (5 * 512).
	credMaxBlob = 5 * 512
)

type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

var (
	advapi32      = windows.NewLazySystemDLL("advapi32.dll")
	procCredRead  = advapi32.NewProc("CredReadW")
	procCredWrite = advapi32.NewProc("CredWriteW")
	procCredDel   = advapi32.NewProc("CredDeleteW")
	procCredFree  = advapi32.NewProc("CredFree")
)

// windowsCredStore keeps secrets in Windows Credential Manager entries of type
// CRED_TYPE_GENERIC, scoped to the current machine and user.
type windowsCredStore struct{}

func defaultCredStore() CredStore { return windowsCredStore{} }

// Name implements CredStore.
func (windowsCredStore) Name() string { return "Windows Credential Manager" }

func keyringTarget(service, account string) string { return service + "/" + account }

// Get implements CredStore.
func (windowsCredStore) Get(ctx context.Context, service, account string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	target, err := windows.UTF16PtrFromString(keyringTarget(service, account))
	if err != nil {
		return "", fmt.Errorf("keyring: target name: %w", err)
	}
	var cred *credentialW
	ok, _, callErr := procCredRead.Call(
		uintptr(unsafe.Pointer(target)),
		credTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&cred)),
	)
	if ok == 0 {
		if errors.Is(callErr, windows.ERROR_NOT_FOUND) {
			return "", ErrCredentialNotFound
		}
		return "", fmt.Errorf("keyring: CredRead: %w", callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred == nil || cred.CredentialBlob == nil || cred.CredentialBlobSize == 0 {
		return "", ErrCredentialNotFound
	}
	blob := unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize)
	return string(blob), nil
}

// Set implements CredStore.
func (windowsCredStore) Set(ctx context.Context, service, account, secret string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(keyringTarget(service, account))
	if err != nil {
		return fmt.Errorf("keyring: target name: %w", err)
	}
	blob := []byte(secret)
	if len(blob) == 0 || len(blob) > credMaxBlob {
		return fmt.Errorf("keyring: secret size %d is outside 1..%d bytes", len(blob), credMaxBlob)
	}
	cred := credentialW{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     &blob[0],
		Persist:            credPersistMachine,
	}
	ok, _, callErr := procCredWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	runtime.KeepAlive(blob)
	if ok == 0 {
		return fmt.Errorf("keyring: CredWrite: %w", callErr)
	}
	return nil
}

// Delete implements CredStore.
func (windowsCredStore) Delete(ctx context.Context, service, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(keyringTarget(service, account))
	if err != nil {
		return fmt.Errorf("keyring: target name: %w", err)
	}
	ok, _, callErr := procCredDel.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 {
		if errors.Is(callErr, windows.ERROR_NOT_FOUND) {
			return ErrCredentialNotFound
		}
		return fmt.Errorf("keyring: CredDelete: %w", callErr)
	}
	return nil
}
