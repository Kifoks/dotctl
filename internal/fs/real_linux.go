//go:build linux

package fs

import (
	"syscall"

	"github.com/dotctl/dotctl/internal/path"
)

// volumeInfoOS returns Linux path limits and filesystem facts.
func volumeInfoOS(root path.AbsPath) (VolumeInfo, error) {
	vi := VolumeInfo{
		CaseSensitive: true,
		MaxPathLen:    4096,
		FSType:        "unknown",
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(root.Native(), &st); err == nil {
		vi.FSType = fsTypeName(int64(st.Type))
		// PATH_MAX is not exposed by Statfs; 4096 is the Linux default.
	}
	return vi, nil
}

// probeJunction always fails on Linux: junctions are a Windows concept.
func probeJunction(dir string) bool { return false }

// fsTypeName maps common Linux magic numbers to names for diagnostics.
func fsTypeName(magic int64) string {
	switch magic {
	case 0xEF53:
		return "ext4"
	case 0x9123683E:
		return "btrfs"
	case 0x01021994:
		return "tmpfs"
	case 0x58465342:
		return "xfs"
	case 0x6969:
		return "nfs"
	case 0x9FA0:
		return "proc"
	case 0x2FC12FC1:
		return "zfs"
	case 0x794C7630:
		return "overlayfs"
	case 0x73636673:
		return "fuse"
	case 0x4D44:
		return "vfat"
	case 0x5346544E:
		return "ntfs"
	case 0x65735546:
		return "fuse"
	default:
		return "unknown"
	}
}
