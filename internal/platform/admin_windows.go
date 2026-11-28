//go:build windows

package platform

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// isAdmin reports whether the process runs with an elevated token.
func isAdmin() bool {
	tok := windows.GetCurrentProcessToken()
	return tok.IsElevated()
}

// developerMode reports whether Windows Developer Mode is enabled, which
// permits unprivileged symlink creation.
func developerMode() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\AppModelUnlock`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AllowDevelopmentWithoutDevLicense")
	return err == nil && v == 1
}
