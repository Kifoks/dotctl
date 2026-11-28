package apply

import (
	"fmt"
	"runtime"

	"github.com/dotctl/dotctl/internal/platform"
)

// Strategy is how a target is materialised.
type Strategy string

// Strategies.
const (
	StrategySymlink  Strategy = "symlink"
	StrategyHardlink Strategy = "hardlink"
	StrategyJunction Strategy = "junction"
	StrategyCopy     Strategy = "copy"
)

// ChooseStrategy resolves the manifest link setting against platform
// capabilities. The note explains any fallback, which the CLI surfaces.
func ChooseStrategy(requested, kind, osName string, caps platform.Capabilities) (Strategy, string) {
	requested = normalizeRequested(requested)
	switch requested {
	case manifestLinkSymlink:
		if caps.Symlink {
			return StrategySymlink, ""
		}
		if kind == "tree" && osName == "windows" && caps.Junction {
			return StrategyJunction, "symlinks unavailable (Developer Mode/elevation required); using a junction"
		}
		return StrategyCopy, "symlinks unavailable (Developer Mode/elevation required); falling back to copy"
	case manifestLinkHardlink:
		if caps.Hardlink {
			return StrategyHardlink, ""
		}
		return StrategyCopy, "hard links unavailable on this volume; falling back to copy"
	case manifestLinkCopy:
		return StrategyCopy, ""
	}
	// auto
	if osName == "windows" {
		if kind == "tree" && caps.Junction {
			return StrategyJunction, "auto: junction for directory trees on Windows"
		}
		return StrategyCopy, "auto: copy on Windows (symlinks need Developer Mode)"
	}
	if caps.Symlink {
		return StrategySymlink, ""
	}
	if caps.Hardlink {
		return StrategyHardlink, "symlinks unavailable; using a hard link"
	}
	return StrategyCopy, "symlinks and hard links unavailable; copying"
}

const (
	manifestLinkAuto     = "auto"
	manifestLinkSymlink  = "symlink"
	manifestLinkHardlink = "hardlink"
	manifestLinkCopy     = "copy"
)

func normalizeRequested(s string) string {
	switch s {
	case "", manifestLinkAuto:
		return manifestLinkAuto
	default:
		return s
	}
}

// describeStrategy renders a strategy for humans.
func describeStrategy(s Strategy, target string) string {
	switch s {
	case StrategySymlink:
		return fmt.Sprintf("symlink -> %s", target)
	case StrategyHardlink:
		return fmt.Sprintf("hardlink -> %s", target)
	case StrategyJunction:
		return fmt.Sprintf("junction -> %s", target)
	default:
		return "copy"
	}
}

// modeEqual compares permission bits with platform semantics: Windows only
// tracks the read-only attribute, so comparing 0644 to 0666 must not trigger a
// permanent "mode changed" loop.
func modeEqual(actual, desired uint32) bool {
	if runtime.GOOS == "windows" {
		return (actual&0o200 == 0) == (desired&0o200 == 0)
	}
	return actual&0o777 == desired&0o777
}
