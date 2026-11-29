package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dotctl/dotctl/internal/apply"
	"github.com/dotctl/dotctl/internal/path"
	"github.com/dotctl/dotctl/internal/scan"
	"github.com/dotctl/dotctl/internal/tui"
)

// ui returns the lazily constructed presentation layer. --json and --no-color
// force plain output; otherwise the terminal is probed with isatty.
func (c *Config) ui() *tui.UI {
	if c.view == nil {
		c.view = tui.New(c.Out, c.Err, c.In, c.NoColor || c.JSON)
	}
	return c.view
}

// styles returns the semantic style set used by tables and inline labels.
func (c *Config) styles() *tui.Styles { return c.ui().Styles }

// shortPath renders a target relative to the user's home directory.
func (c *Config) shortPath(p path.AbsPath) string {
	if c.home != "" {
		if rel, err := p.RelTo(c.home); err == nil && rel.Valid() {
			return "~/" + string(rel)
		}
	}
	return p.String()
}

func (c *Config) title(text string) { c.ui().Title(text) }

// newProgress returns a progress indicator, or nil when output is suppressed
// by --quiet / --json. A nil *tui.Progress is safe to call.
func (c *Config) newProgress(label string, total int) *tui.Progress {
	if c.Quiet || c.JSON {
		return nil
	}
	return c.ui().NewProgress(label, total)
}

func (c *Config) successf(format string, args ...any) { c.ui().Success(format, args...) }

func (c *Config) infof(format string, args ...any) { c.ui().Info(format, args...) }

// diffStyle maps dotctl's semantic palette onto the apply package's
// presentation hooks. Plain output returns the zero value (an exact unified
// diff), which is what --no-color, --json, and pipes get.
func (c *Config) diffStyle() apply.DiffStyle {
	st := c.ui().Styles
	if !st.Enabled() {
		return apply.DiffStyle{}
	}
	return apply.DiffStyle{
		Header: func(f apply.FileDiff) string {
			kind, label := diffMeta(f.Kind)
			return fmt.Sprintf("%s %s  %s",
				st.Paint(kind, st.Icon(kind)),
				st.Strong(kind, label),
				st.Path(c.shortPath(f.Target)),
			)
		},
		Added:   st.Green,
		Removed: st.Red,
		Context: st.Muted,
		Hunk:    st.Cyan,
		Dim:     st.Muted,
		Note:    st.Muted,
	}
}

// renderDiff renders a preview with semantic colors and file headings.
func (c *Config) renderDiff(d *apply.DiffSet) string {
	return d.Render(c.diffStyle())
}

// colorizeDiffText styles a pre-rendered unified diff (used by scan --review).
func (c *Config) colorizeDiffText(text string) string {
	return apply.ColorizeUnified(text, c.diffStyle())
}

func diffMeta(kind string) (tui.Kind, string) {
	switch kind {
	case "create":
		return tui.KindSuccess, "create"
	case "update":
		return tui.KindInfo, "update"
	case "mode":
		return tui.KindAccent, "chmod"
	case "link":
		return tui.KindInfo, "link"
	case "remove":
		return tui.KindError, "remove"
	case "skip":
		return tui.KindMuted, "skip"
	case "conflict":
		return tui.KindError, "conflict"
	default:
		return tui.KindInfo, kind
	}
}

// Status badges. They stay identical in plain mode so they remain greppable.
const (
	badgeInSync    = "[ IN SYNC ]"
	badgeModified  = "[ MODIFIED ]"
	badgeConflict  = "[ CONFLICT ]"
	badgeSkipped   = "[ SKIPPED ]"
	badgeProposed  = "[ PROPOSED ]"
	badgeReported  = "[ REPORTED ]"
	badgeAdopted   = "[ ADOPTED ]"
	badgeOK        = "[ OK ]"
	badgeWarn      = "[ WARN ]"
	badgeInfo      = "[ INFO ]"
	badgeMissing   = "[ MISSING ]"
	badgeDisabled  = "[ OFF ]"
	badgeAvailable = "[ AVAILABLE ]"
)

// statusTable renders one row per manifest entry with its drift state.
func (c *Config) statusTable(plan *apply.Plan) string {
	conflicts := make(map[string]bool, len(plan.Conflicts))
	for _, id := range plan.Conflicts {
		conflicts[id] = true
	}
	type row struct {
		id, target, badge string
		kind              tui.Kind
	}
	rows := make([]row, 0, len(plan.Entries))
	for _, ep := range plan.Entries {
		r := row{id: ep.Entry.ID, target: c.shortPath(ep.Entry.Target)}
		switch {
		case ep.Skip:
			r.badge, r.kind = badgeSkipped, tui.KindMuted
		case conflicts[ep.Entry.ID] || ep.Drift:
			r.badge, r.kind = badgeConflict, tui.KindError
		case len(ep.Actions) > 0:
			r.badge, r.kind = badgeModified, tui.KindWarning
		default:
			r.badge, r.kind = badgeInSync, tui.KindSuccess
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })

	cells := make([][]string, 0, len(rows))
	statusKinds := make([]tui.Kind, 0, len(rows))
	targetKinds := make([]tui.Kind, 0, len(rows))
	for _, r := range rows {
		cells = append(cells, []string{r.id, r.target, r.badge})
		statusKinds = append(statusKinds, r.kind)
		targetKinds = append(targetKinds, tui.KindInfo)
	}
	return c.ui().RenderTable(tui.TableSpec{
		Headers: []string{"ID", "TARGET PATH", "STATUS"},
		Rows:    cells,
		Kinds:   map[int][]tui.Kind{1: targetKinds, 2: statusKinds},
	})
}

// pendingTable summarises the actions apply is about to take.
func (c *Config) pendingTable(plan *apply.Plan) string {
	type row struct {
		id, action, target string
		kind               tui.Kind
	}
	rows := make([]row, 0, len(plan.Entries))
	for _, ep := range plan.Entries {
		if ep.Skip || len(ep.Actions) == 0 {
			continue
		}
		action, kind := actionSummary(ep.Actions)
		rows = append(rows, row{
			id: ep.Entry.ID, action: action,
			target: c.shortPath(ep.Entry.Target), kind: kind,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })

	cells := make([][]string, 0, len(rows))
	actionKinds := make([]tui.Kind, 0, len(rows))
	targetKinds := make([]tui.Kind, 0, len(rows))
	for _, r := range rows {
		cells = append(cells, []string{r.id, r.action, r.target})
		actionKinds = append(actionKinds, r.kind)
		targetKinds = append(targetKinds, tui.KindInfo)
	}
	return c.ui().RenderTable(tui.TableSpec{
		Headers: []string{"ENTRY", "ACTION", "TARGET"},
		Rows:    cells,
		Kinds:   map[int][]tui.Kind{1: actionKinds, 2: targetKinds},
	})
}

// actionSummary names the dominant action of an entry.
func actionSummary(actions []apply.Action) (string, tui.Kind) {
	for _, a := range actions {
		switch a.Kind {
		case apply.ActionSymlink, apply.ActionHardlink, apply.ActionJunction:
			return "link", tui.KindInfo
		case apply.ActionWrite:
			if a.Reason == "create" {
				return "create", tui.KindSuccess
			}
			return "update", tui.KindWarning
		case apply.ActionChmod:
			return "chmod", tui.KindAccent
		}
	}
	for _, a := range actions {
		switch a.Kind {
		case apply.ActionRemove:
			return "remove", tui.KindError
		case apply.ActionMkdir:
			return "mkdir", tui.KindMuted
		}
	}
	return "change", tui.KindInfo
}

// renderPlanNotes renders skips, notes, and plan warnings.
func (c *Config) renderPlanNotes(plan *apply.Plan) string {
	u := c.ui()
	var b strings.Builder
	for _, ep := range plan.Entries {
		if ep.Skip {
			b.WriteString(u.StatusLine(tui.KindMuted, "skip "+ep.Entry.ID+":", ep.SkipReason))
			continue
		}
		for _, note := range ep.Notes {
			b.WriteString(u.StatusLine(tui.KindInfo, "note "+ep.Entry.ID+":", note))
		}
	}
	for _, w := range plan.Warnings {
		b.WriteString(u.StatusLine(tui.KindWarning, "warning:", w))
	}
	return b.String()
}

// printReport renders the outcome of an apply run.
func (c *Config) printReport(report apply.Report) {
	u := c.ui()
	for _, id := range report.Changed {
		c.printf("%s", u.StatusLine(tui.KindSuccess, "changed", id))
	}
	for _, id := range report.UpToDate {
		if c.log != nil {
			c.log.Debug("up to date", "entry", id)
		}
	}
	for _, s := range report.Skipped {
		c.printf("%s", u.StatusLine(tui.KindMuted, "skipped", s))
	}
	for _, conflict := range report.Conflicts {
		c.printf("%s", u.StatusLine(tui.KindError, "conflict", conflict))
	}
	for _, e := range report.Errors {
		u.Warn("%v", e)
	}
	if report.BackupID != "" {
		c.printf("%s", u.StatusLine(tui.KindInfo, "backup", report.BackupID))
	}
}

// diffJSON is the machine-readable form of a diff preview.
func diffJSON(d *apply.DiffSet) []map[string]any {
	if d == nil {
		return []map[string]any{}
	}
	files := make([]map[string]any, 0, len(d.Files))
	for _, f := range d.Files {
		entry := map[string]any{
			"entry_id": f.EntryID,
			"kind":     f.Kind,
			"target":   f.Target.String(),
		}
		if f.Note != "" {
			entry["note"] = f.Note
		}
		if f.Binary {
			entry["binary"] = true
		}
		if f.Unified != "" {
			entry["diff"] = f.Unified
		}
		files = append(files, entry)
	}
	return files
}

// candidateTable lists what scan discovered.
func (c *Config) candidateTable(res scan.Result) string {
	if len(res.Candidates) == 0 {
		return ""
	}
	type row struct {
		id, target, source, confidence, badge string
		kind                                  tui.Kind
	}
	rows := make([]row, 0, len(res.Candidates))
	for _, cand := range res.Candidates {
		r := row{
			id:         cand.ID,
			target:     c.shortPath(cand.Target),
			source:     string(cand.Source),
			confidence: cand.Confidence.String(),
			badge:      badgeReported,
			kind:       tui.KindMuted,
		}
		if cand.Managed {
			r.badge, r.kind = badgeProposed, tui.KindSuccess
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })

	cells := make([][]string, 0, len(rows))
	statusKinds := make([]tui.Kind, 0, len(rows))
	for _, r := range rows {
		cells = append(cells, []string{r.id, r.target, r.source, r.confidence, r.badge})
		statusKinds = append(statusKinds, r.kind)
	}
	return c.ui().RenderTable(tui.TableSpec{
		Headers: []string{"ID", "TARGET", "SOURCE", "CONFIDENCE", "STATUS"},
		Rows:    cells,
		Kinds:   map[int][]tui.Kind{4: statusKinds},
	})
}

// adoptionTable lists files copied into the repo by scan --adopt.
func (c *Config) adoptionTable(r scan.AdoptResult) string {
	if len(r.Adopted) == 0 {
		return ""
	}
	rows := make([][]string, 0, len(r.Adopted))
	kinds := make([]tui.Kind, 0, len(r.Adopted))
	for _, a := range r.Adopted {
		rows = append(rows, []string{c.shortPath(a.Target), string(a.Source), a.Strategy, badgeAdopted})
		kinds = append(kinds, tui.KindSuccess)
	}
	return c.ui().RenderTable(tui.TableSpec{
		Headers: []string{"TARGET", "SOURCE", "STRATEGY", "STATUS"},
		Rows:    rows,
		Kinds:   map[int][]tui.Kind{3: kinds},
	})
}

// availabilityBadge maps a package manager state to a badge and color.
func availabilityBadge(state string) (string, tui.Kind) {
	switch state {
	case "available":
		return badgeAvailable, tui.KindSuccess
	case "needs-privilege", "needs-setup":
		return tui.BadgeLabel(strings.ToUpper(strings.ReplaceAll(state, "-", " "))), tui.KindWarning
	case "cli-missing", "unsupported-os":
		return tui.BadgeLabel(strings.ToUpper(strings.ReplaceAll(state, "-", " "))), tui.KindMuted
	default:
		return tui.BadgeLabel(strings.ToUpper(strings.ReplaceAll(state, "-", " "))), tui.KindError
	}
}
