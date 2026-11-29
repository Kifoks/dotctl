package tui

import (
	"context"
	"fmt"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

type spinnerDoneMsg struct{ err error }

type spinnerModel struct {
	spinner spinner.Model
	label   string
	styles  *Styles
	err     error
}

func (m spinnerModel) Init() tea.Cmd { return m.spinner.Tick }

func (m spinnerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinnerDoneMsg:
		m.err = msg.err
		return m, tea.Quit
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m spinnerModel) View() string {
	frame := m.spinner.View()
	label := m.label
	if m.styles != nil && m.styles.Enabled() {
		frame = m.styles.Paint(KindInfo, frame)
		label = m.styles.Muted(label)
	}
	return fmt.Sprintf("%s %s", frame, label)
}

// Spinner runs fn while showing an animated spinner on an interactive
// terminal. When output is piped or plain, fn runs without decoration and
// nothing is printed.
func (u *UI) Spinner(ctx context.Context, label string, fn func(context.Context) error) error {
	if u == nil || !u.Fancy || fn == nil {
		return fn(ctx)
	}
	model := spinnerModel{
		spinner: spinner.New(spinner.WithSpinner(spinner.Dot)),
		label:   label,
		styles:  u.Styles,
	}
	program := tea.NewProgram(model, tea.WithOutput(u.Out), tea.WithInput(nil))
	done := make(chan struct{})
	go func() {
		defer close(done)
		program.Send(spinnerDoneMsg{err: fn(ctx)})
	}()
	final, err := program.Run()
	if err != nil {
		<-done
		return fmt.Errorf("%s: %w", label, err)
	}
	<-done
	if m, ok := final.(spinnerModel); ok && m.err != nil {
		return m.err
	}
	return nil
}
