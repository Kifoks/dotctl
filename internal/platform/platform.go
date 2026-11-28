// Package platform abstracts the operating system: paths, shell and editor
// config discovery, package manager hints, privileges, and filesystem
// capabilities.
//
// Platform is an interface with one implementation per supported OS, so tests
// can substitute a fake and so every "is this Windows?" question is answered
// in exactly one place.
package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// OS is a supported operating system.
type OS string

// Supported operating systems.
const (
	Linux   OS = "linux"
	Windows OS = "windows"
	Unknown OS = "unknown"
)

// Arch is a supported CPU architecture.
type Arch string

// Supported architectures.
const (
	AMD64 Arch = "amd64"
	ARM64 Arch = "arm64"
	Other Arch = "other"
)

// ErrUnsupportedOS is returned on any operating system other than Linux and
// Windows. macOS is deliberately not supported.
var ErrUnsupportedOS = errors.New("dotctl supports Linux and Windows only (amd64 and arm64); macOS is not supported")

// Capabilities describes what the current machine allows.
type Capabilities struct {
	Symlink       bool
	Junction      bool
	Hardlink      bool
	Admin         bool
	LongPaths     bool
	DeveloperMode bool
	MaxPathLen    int
}

// ShellConfig is a discovered shell configuration file.
type ShellConfig struct {
	ID       string
	Kind     string
	Path     path.AbsPath
	Shell    string
	Scope    string
	Exists   bool
	Detected string
}

// AppConfig is a discovered application configuration file or directory.
type AppConfig struct {
	ID   string
	Path path.AbsPath
	Kind string // "dir" or "file"
}

// Distro describes the Linux distribution family. On Windows it is a fixed
// value with Family "windows".
type Distro struct {
	ID     string
	Family string
	WSL    bool
}

// Platform is the operating system abstraction.
type Platform interface {
	OS() OS
	Arch() Arch
	Caps(ctx context.Context) (Capabilities, error)

	Home(ctx context.Context) (path.AbsPath, error)
	ConfigDir(ctx context.Context) (path.AbsPath, error)
	StateDir(ctx context.Context) (path.AbsPath, error)
	CacheDir(ctx context.Context) (path.AbsPath, error)
	RuntimeDir(ctx context.Context) (path.AbsPath, bool)

	ShellConfigs(ctx context.Context) ([]ShellConfig, error)
	EditorConfigs(ctx context.Context) ([]AppConfig, error)
	SSHConfigs(ctx context.Context) ([]AppConfig, error)
	TerminalConfigs(ctx context.Context) ([]AppConfig, error)
	WSLConfigs(ctx context.Context) ([]AppConfig, error)

	PackageManagerHints() []string
	DetectDistro(ctx context.Context) (Distro, error)
	Hostname() string
	User() string
}

// ArchOf maps runtime.GOARCH onto the supported set.
func ArchOf(goarch string) Arch {
	switch goarch {
	case "amd64":
		return AMD64
	case "arm64":
		return ARM64
	default:
		return Other
	}
}

// base carries the implementation shared by the Linux and Windows platforms.
type base struct {
	f fs.FS

	homeOnce sync.Once
	home     path.AbsPath
	homeErr  error

	capsOnce sync.Once
	caps     Capabilities
	capsErr  error
}

func newBase(f fs.FS) base { return base{f: f} }

// Home returns the user's home directory.
func (b *base) Home(ctx context.Context) (path.AbsPath, error) {
	b.homeOnce.Do(func() {
		h, err := os.UserHomeDir()
		if err != nil {
			b.homeErr = fmt.Errorf("resolve home directory: %w", err)
			return
		}
		abs, err := path.Expand(path.ExtPath(h), path.Env{Lookup: os.LookupEnv})
		if err != nil {
			b.homeErr = fmt.Errorf("resolve home directory %q: %w", h, err)
			return
		}
		b.home = abs
	})
	return b.home, b.homeErr
}

func (b *base) expand(ctx context.Context, e path.ExtPath) (path.AbsPath, error) {
	home, err := b.Home(ctx)
	if err != nil {
		return "", err
	}
	return path.Expand(e, path.Env{Home: home.Native(), Lookup: os.LookupEnv})
}

func (b *base) Caps(ctx context.Context) (Capabilities, error) {
	b.capsOnce.Do(func() {
		home, err := b.Home(ctx)
		if err != nil {
			b.capsErr = err
			return
		}
		vi, err := b.f.VolumeInfo(ctx, home)
		if err != nil {
			b.capsErr = fmt.Errorf("probe filesystem capabilities: %w", err)
			return
		}
		b.caps = Capabilities{
			Symlink:       vi.SymlinkOK,
			Junction:      vi.JunctionOK,
			Hardlink:      vi.HardlinkOK,
			Admin:         isAdmin(),
			LongPaths:     vi.LongPaths,
			DeveloperMode: developerMode(),
			MaxPathLen:    vi.MaxPathLen,
		}
	})
	return b.caps, b.capsErr
}

// Hostname returns the machine name, or "" when unavailable.
func (b *base) Hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

// User returns the current user name, or "" when unavailable.
func (b *base) User() string {
	if u := os.Getenv("USER"); u != "" && runtime.GOOS != "windows" {
		return u
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u
	}
	return os.Getenv("USER")
}

// exists reports whether p exists, tolerating permission errors.
func (b *base) exists(ctx context.Context, p path.AbsPath) bool {
	ok, err := fs.Exists(ctx, b.f, p)
	return err == nil && ok
}

// New returns the Platform implementation for the current OS.
func New(f fs.FS) Platform { return newPlatform(f) }

// Supported reports whether goos is supported.
func Supported(goos OS) bool { return goos == Linux || goos == Windows }
