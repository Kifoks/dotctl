// Package dotctl is the stable public surface for embedding dotctl.
//
// It is deliberately small: the command-line tool is the primary interface.
// Everything here is supported across minor versions; internal/ packages are
// not.
package dotctl

import (
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/version"
)

// Manifest is the parsed form of manifest.toml.
type Manifest = manifest.Manifest

// Entry is a resolved dotfile entry.
type Entry = manifest.Entry

// Resolved is a manifest after profile and OS resolution.
type Resolved = manifest.Resolved

// ParseManifest parses and validates manifest bytes (schema 1).
func ParseManifest(data []byte) (*Manifest, error) { return manifest.Parse(data) }

// Resolve applies profiles and OS overlays to a manifest.
func Resolve(m *Manifest, opts manifest.ResolveOptions) (*Resolved, error) {
	return manifest.Resolve(m, opts)
}

// Version returns the build version string.
func Version() string { return version.String() }
