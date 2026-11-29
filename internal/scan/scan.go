// Package scan discovers existing configuration and installed package
// managers, then proposes a manifest.
package scan

import (
	"context"

	"github.com/dotctl/dotctl/internal/fs"
	"github.com/dotctl/dotctl/internal/manifest"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/pkgmgr"
	"github.com/dotctl/dotctl/internal/platform"
)

// Confidence expresses how sure a detector is about a candidate.
type Confidence int

// Confidence levels.
const (
	Low Confidence = iota
	Medium
	High
)

// String implements fmt.Stringer.
func (c Confidence) String() string {
	switch c {
	case High:
		return "high"
	case Medium:
		return "medium"
	default:
		return "low"
	}
}

// Candidate is one discovered configuration file or directory.
type Candidate struct {
	ID         string
	Source     path.RelPath
	Target     path.AbsPath
	Kind       string
	OS         platform.OS
	Detector   string
	Encrypted  bool
	Managed    bool
	Confidence Confidence
	Note       string
}

// Env is what detectors are given.
type Env struct {
	Platform platform.Platform
	FS       fs.FS
	Home     path.AbsPath
	Cfg      manifest.ScanConfig
}

// Detector finds one family of configuration.
type Detector interface {
	ID() string
	OSes() []platform.OS
	Detect(ctx context.Context, env Env) ([]Candidate, error)
}

// Result is the outcome of a scan.
type Result struct {
	Candidates []Candidate
	Managers   []pkgmgr.AvailabilityReport
	Warnings   []string
}

// AdoptConfig describes one `scan --write --adopt` run.
type AdoptConfig struct {
	FS           fs.FS
	Repo         path.AbsPath
	OS           platform.OS
	Caps         platform.Capabilities
	LinkStrategy string
	Force        bool
	// BackupDir is where original targets are preserved before replacement.
	BackupDir path.AbsPath
	// Candidates are the managed files discovered by the detectors.
	Candidates []Candidate
	// Entries are the merged manifest entries the candidates map onto.
	Entries []manifest.Dotfile
}

// AdoptedFile records one successfully adopted target.
type AdoptedFile struct {
	ID       string
	Source   path.RelPath
	Target   path.AbsPath
	Strategy string
}

// SkippedAdoption records one candidate that was not adopted.
type SkippedAdoption struct {
	ID     string
	Target path.AbsPath
	Reason string
}

// AdoptResult is what `scan --write --adopt` did.
type AdoptResult struct {
	Adopted  []AdoptedFile
	Skipped  []SkippedAdoption
	BackupID string
}

// Empty reports whether no file was adopted.
func (r AdoptResult) Empty() bool { return len(r.Adopted) == 0 }

// Scanner runs detectors.
type Scanner struct {
	Detectors []Detector
	// Progress, when set, receives the 1-based detector index, the number of
	// detectors that will run, and the detector id before each one runs.
	Progress func(index, total int, detector string)
}

// New returns a Scanner with the default detectors.
func New() *Scanner { return &Scanner{Detectors: defaultDetectors()} }

// SupportedIDs lists the detector ids that run on os. Callers use it to size a
// progress indicator before starting the scan.
func (s *Scanner) SupportedIDs(os platform.OS) []string {
	ids := make([]string, 0, len(s.Detectors))
	for _, d := range s.Detectors {
		if supportsOS(d, os) {
			ids = append(ids, d.ID())
		}
	}
	return ids
}

// Run executes every detector that supports the current OS.
func (s *Scanner) Run(ctx context.Context, env Env) (Result, error) {
	var res Result
	seen := map[string]bool{}
	total := len(s.SupportedIDs(env.Platform.OS()))
	index := 0
	for _, d := range s.Detectors {
		if !supportsOS(d, env.Platform.OS()) {
			continue
		}
		index++
		if s.Progress != nil {
			s.Progress(index, total, d.ID())
		}
		cands, err := d.Detect(ctx, env)
		if err != nil {
			res.Warnings = append(res.Warnings, d.ID()+": "+err.Error())
			continue
		}
		for _, c := range cands {
			c.Detector = d.ID()
			c.OS = env.Platform.OS()
			if c.Kind == "" {
				c.Kind = manifest.KindFile
			}
			if c.Target == "" {
				continue
			}
			key := c.Target.Key()
			if seen[key] {
				continue
			}
			if ignored(env.Cfg.Ignore, c.Target, env.Home) {
				continue
			}
			seen[key] = true
			res.Candidates = append(res.Candidates, c)
		}
	}
	return res, nil
}

func supportsOS(d Detector, os platform.OS) bool {
	for _, o := range d.OSes() {
		if o == os {
			return true
		}
	}
	return false
}
