package tui

import (
	"context"
	"errors"

	"github.com/charmbracelet/huh"
)

// ErrNotInteractive is returned by Confirm when the streams are not a TTY.
var ErrNotInteractive = errors.New("tui: not an interactive terminal")

// Confirm asks a yes/no question with huh on interactive terminals. Callers
// should fall back to a line-based prompt when ErrNotInteractive is returned.
func (u *UI) Confirm(ctx context.Context, title, description string) (bool, error) {
	if u == nil || !u.Interactive {
		return false, ErrNotInteractive
	}
	var value bool
	field := huh.NewConfirm().
		Title(title).
		Description(description).
		Affirmative("Apply").
		Negative("Cancel").
		Value(&value)
	form := huh.NewForm(huh.NewGroup(field)).
		WithTheme(huh.ThemeCharm()).
		WithInput(u.In).
		WithOutput(u.Out)
	if err := form.RunWithContext(ctx); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return false, nil
		}
		return false, err
	}
	return value, nil
}
