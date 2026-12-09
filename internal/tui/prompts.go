package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
)

var promptPhases = []suggestion{
	{"plan", "How to propose and verify the work"},
	{"work", "How to implement the task"},
	{"validation", "What to look for when reviewing changes"},
	{"rework", "How to plan and fix a failed check"},
}

type phaseEditor struct {
	phase, message string
	input          textarea.Model
}

func (m *Model) openPhase(phase string) {
	cfg, err := config.Load(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.MaxHeight = 0
	input.Placeholder = "Add instructions in your own words…"
	input.SetValue(cfg.Prompts[phase])
	m.editPhase = &phaseEditor{phase: phase, input: input}
	m.editPhase.resize(m.width, m.height)
	m.editPhase.input.Focus()
	m.help = false
}
func (e *phaseEditor) resize(w, h int) {
	e.input.SetWidth(max(1, w-2))
	e.input.SetHeight(max(1, min(14, h-5)))
}
func (m Model) editPrompt(msg tea.Msg) (tea.Model, tea.Cmd) {
	e := m.editPhase
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "esc":
			m.editPhase = nil
			return m, nil
		case "ctrl+s":
			if err := config.SavePrompt(m.repo, e.phase, e.input.Value()); err != nil {
				e.message = err.Error()
				return m, nil
			}
			m.editPhase = nil
			m.flash = "Saved " + e.phase + " instructions for new tasks"
			return m, nil
		case "ctrl+r":
			e.input.Reset()
			return m, nil
		}
	}
	var cmd tea.Cmd
	e.input, cmd = e.input.Update(msg)
	return m, cmd
}
func (e *phaseEditor) view(width int) string {
	lines := []string{titleStyle.Render(trunc("Project prompts · "+e.phase, width)), trunc("Add guidance to the task instructions. Leave blank for the default.", width), e.input.View()}
	if e.message != "" {
		lines = append(lines, trunc(e.message, width))
	}
	return strings.Join(append(lines, trunc("Ctrl+S save · Ctrl+R clear · Esc cancel", width)), "\n")
}
