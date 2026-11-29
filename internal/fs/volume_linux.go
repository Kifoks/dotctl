//go:build linux

package fs

import (
	"os"
	"syscall"

	"github.com/dotctl/dotctl/internal/path"
)

// volumeRoot reduces a path to the mount point that holds it. Comparing root
// values is how dotctl decides whether a hard link can be created: two paths on
// different mounts (even different partitions of the same disk) cannot be
// linked, and the mount point is what identifies the volume.
func volumeRoot(p path.AbsPath) path.AbsPath {
	cur := p.String()
	// The path itself may not exist yet; its nearest existing ancestor still
	// identifies the volume.
	for {
		if _, ok := deviceOf(cur); ok {
			break
		}
		parent := path.AbsPath(cur).Dir()
		if parent.String() == cur {
			return path.AbsPath("/")
		}
		cur = parent.String()
	}
	dev, ok := deviceOf(cur)
	if !ok {
		return path.AbsPath("/")
	}
	for {
		parent := path.AbsPath(cur).Dir()
		if parent.String() == cur || parent.String() == "." {
			return path.AbsPath(cur)
		}
		pdev, ok := deviceOf(parent.String())
		if !ok || pdev != dev {
			return path.AbsPath(cur)
		}
		cur = parent.String()
	}
}

func deviceOf(p string) (uint64, bool) {
	st, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(sys.Dev), true
}
