//go:build !linux && !windows

package platform

import (
	"context"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/path"
)

// unsupportedPlatform keeps `dotctl version` and `dotctl --help` working on
// unsupported systems (including macOS) while every real operation fails with
// a clear error instead of half-working.
type unsupportedPlatform struct{ base }

func newPlatform(f fs.FS) Platform { return &unsupportedPlatform{base: newBase(f)} }

func (p *unsupportedPlatform) OS() OS     { return Unknown }
func (p *unsupportedPlatform) Arch() Arch { return Other }

func errUnsupported() error { return ErrUnsupportedOS }

func (p *unsupportedPlatform) Caps(ctx context.Context) (Capabilities, error) {
	return Capabilities{}, errUnsupported()
}
func (p *unsupportedPlatform) Home(ctx context.Context) (path.AbsPath, error) {
	return "", errUnsupported()
}
func (p *unsupportedPlatform) ConfigDir(ctx context.Context) (path.AbsPath, error) {
	return "", errUnsupported()
}
func (p *unsupportedPlatform) StateDir(ctx context.Context) (path.AbsPath, error) {
	return "", errUnsupported()
}
func (p *unsupportedPlatform) CacheDir(ctx context.Context) (path.AbsPath, error) {
	return "", errUnsupported()
}
func (p *unsupportedPlatform) RuntimeDir(ctx context.Context) (path.AbsPath, bool) { return "", false }
func (p *unsupportedPlatform) ShellConfigs(ctx context.Context) ([]ShellConfig, error) {
	return nil, errUnsupported()
}
func (p *unsupportedPlatform) EditorConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, errUnsupported()
}
func (p *unsupportedPlatform) SSHConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, errUnsupported()
}
func (p *unsupportedPlatform) TerminalConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, errUnsupported()
}
func (p *unsupportedPlatform) WSLConfigs(ctx context.Context) ([]AppConfig, error) {
	return nil, errUnsupported()
}
func (p *unsupportedPlatform) PackageManagerHints() []string { return nil }
func (p *unsupportedPlatform) DetectDistro(ctx context.Context) (Distro, error) {
	return Distro{ID: "unsupported", Family: "unsupported"}, nil
}

func isAdmin() bool       { return false }
func developerMode() bool { return false }
