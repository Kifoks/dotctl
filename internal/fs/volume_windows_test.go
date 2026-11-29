//go:build windows

package fs

import (
	"testing"

	"github.com/dotctl/dotctl/internal/path"
)

func TestVolumeRootWindowsDrive(t *testing.T) {
	for _, in := range []string{"C:/Users/Kifoks/x", "C:/", "c:/Users"} {
		if got := volumeRoot(path.AbsPath(in)).String(); got != "C:/" {
			t.Errorf("volumeRoot(%q) = %q, want C:/", in, got)
		}
	}
}

func TestVolumeRootWindowsUNC(t *testing.T) {
	got := volumeRoot(path.AbsPath("//server/share/dir/file")).String()
	if got != "//server/share" {
		t.Errorf("volumeRoot(UNC) = %q, want //server/share", got)
	}
}
