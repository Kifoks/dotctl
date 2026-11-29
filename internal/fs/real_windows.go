//go:build windows

package fs

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/dotctl/dotctl/internal/path"
)

const (
	fsctlSetReparsePoint   = 0x000900A4
	ioReparseTagMountPoint = 0xA0000003
)

// volumeInfoOS returns Windows path limits and long-path state.
func volumeInfoOS(root path.AbsPath) (VolumeInfo, error) {
	long := longPathsEnabled()
	maxLen := 260
	if long {
		maxLen = 32767
	}
	return VolumeInfo{
		FSType:        "windows",
		CaseSensitive: false,
		MaxPathLen:    maxLen,
		LongPaths:     long,
		JunctionOK:    true,
	}, nil
}

// longPathsEnabled reports whether the machine allows paths over MAX_PATH.
func longPathsEnabled() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Control\FileSystem`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("LongPathsEnabled")
	return err == nil && v == 1
}

// probeJunction verifies junction creation works, which needs no privileges.
func probeJunction(dir string) bool {
	target := filepath.Join(dir, "jtarget")
	link := filepath.Join(dir, "jlink")
	if err := os.Mkdir(target, 0o755); err != nil {
		return false
	}
	if err := createJunction(link, target); err != nil {
		return false
	}
	return true
}

// Junction creates a directory junction, which does not require Developer
// Mode or elevation.
func (r *RealFS) Junction(ctx context.Context, target, link path.AbsPath) error {
	return createJunction(link.Native(), target.Native())
}

// createJunction writes a mount-point reparse buffer to a new directory.
func createJunction(link, target string) error {
	linkAbs, err := filepath.Abs(link)
	if err != nil {
		return err
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if err := os.Mkdir(linkAbs, 0o755); err != nil {
		return fmt.Errorf("create junction %s: %w", linkAbs, err)
	}
	if err := writeJunctionReparse(linkAbs, targetAbs); err != nil {
		if remErr := os.RemoveAll(linkAbs); remErr != nil {
			return fmt.Errorf("remove failed junction %s: %w (original: %v)", linkAbs, remErr, err)
		}
		return err
	}
	return nil
}

func writeJunctionReparse(linkAbs, targetAbs string) error {
	substitute := `\??\` + targetAbs
	printName := targetAbs
	subU, err := windows.UTF16FromString(substitute)
	if err != nil {
		return err
	}
	printU, err := windows.UTF16FromString(printName)
	if err != nil {
		return err
	}
	// UTF16FromString includes a terminating NUL.
	subBytes := (*[1 << 20]byte)(unsafe.Pointer(&subU[0]))[: len(subU)*2 : len(subU)*2]
	printBytes := (*[1 << 20]byte)(unsafe.Pointer(&printU[0]))[: len(printU)*2 : len(printU)*2]

	pathBuffer := make([]byte, 0, len(subBytes)+len(printBytes))
	pathBuffer = append(pathBuffer, subBytes...)
	pathBuffer = append(pathBuffer, printBytes...)

	mountPoint := make([]byte, 8+len(pathBuffer))
	binary.LittleEndian.PutUint16(mountPoint[0:], 0)                         // SubstituteNameOffset
	binary.LittleEndian.PutUint16(mountPoint[2:], uint16(len(subBytes)-2))   // SubstituteNameLength
	binary.LittleEndian.PutUint16(mountPoint[4:], uint16(len(subBytes)))     // PrintNameOffset
	binary.LittleEndian.PutUint16(mountPoint[6:], uint16(len(printBytes)-2)) // PrintNameLength
	copy(mountPoint[8:], pathBuffer)

	buf := make([]byte, 8+len(mountPoint))
	binary.LittleEndian.PutUint32(buf[0:], ioReparseTagMountPoint)
	binary.LittleEndian.PutUint16(buf[4:], uint16(len(mountPoint)))
	// buf[6:8] is Reserved, left zero.
	copy(buf[8:], mountPoint)

	p, err := windows.UTF16PtrFromString(linkAbs)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open junction %s: %w", linkAbs, err)
	}
	defer windows.CloseHandle(h)

	var returned uint32
	if err := windows.DeviceIoControl(h, fsctlSetReparsePoint,
		&buf[0], uint32(len(buf)), nil, 0, &returned, nil); err != nil {
		return fmt.Errorf("set junction reparse point on %s: %w", linkAbs, err)
	}
	return nil
}

// volumeRoot reduces a path to its volume root, so that a hard link is only
// attempted when source and target share a volume.
func volumeRoot(p path.AbsPath) path.AbsPath {
	s := p.String()
	if strings.HasPrefix(s, "//") {
		t := s[2:]
		i := strings.IndexByte(t, '/')
		if i < 0 {
			return path.AbsPath("//" + t + "/")
		}
		u := t[i+1:]
		j := strings.IndexByte(u, '/')
		share := u
		if j >= 0 {
			share = u[:j]
		}
		return path.AbsPath("//" + t[:i] + "/" + share)
	}
	if len(s) >= 2 && s[1] == ':' {
		return path.AbsPath(strings.ToUpper(s[:2]) + "/")
	}
	return path.AbsPath(strings.ToUpper(s))
}
