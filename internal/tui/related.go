package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

type linkPicker struct {
	title   string
	choices []store.TaskLink
	cursor  int
}

// Keep this list separate from the board cursor and history filter.
// A card outside a search result can still be opened and backed out of.
func (m *Model) pickLink() {
	if t := m.selected(); t != nil && !m.inbox.open && len(t.Related) > 0 {
		m.links = &linkPicker{title: taskName(t.Prompt), choices: slices.Clone(t.Related)}
	}
}

func (m Model) linkKey(key string) (tea.Model, tea.Cmd) {
	p := m.links
	switch key {
	case "esc", "q":
		m.links = nil
	case "up", "k":
		p.cursor = max(0, p.cursor-1)
	case "down", "j":
		p.cursor = min(len(p.choices)-1, p.cursor+1)
	case "home":
		p.cursor = 0
	case "end":
		p.cursor = len(p.choices) - 1
	case "enter":
		id := p.choices[p.cursor].ID
		m.links = nil
		if !slices.ContainsFunc(m.snap.Tasks, func(t store.Task) bool { return t.ID == id }) {
			m.flash = "That request is unavailable. Refresh the project."
			return m, nil
		}
		m.detailPath = append(m.detailPath, id)
		m.openDetail()
	}
	return m, nil
}

func (p *linkPicker) view(w, h int) string {
	top := []string{masthead("Related requests", max(1, w), false, 0), mutedStyle.Render(p.title)}
	bottom := []string{mutedStyle.Render("↑↓ choose · Enter open · Esc back")}
	return panel(w, h, top, bottom, func(limit int) []string {
		rows := 1
		if limit >= 4 {
			rows = 2
		}
		n := max(1, limit/rows)
		start := max(0, min(p.cursor-n/2, len(p.choices)-n))
		var lines []string
		for i := start; i < min(len(p.choices), start+n); i++ {
			link := p.choices[i]
			line := link.Label() + " · " + oneLine(outputText(link.Title))
			if i == p.cursor {
				lines = append(lines, selStyle.Render(fit("> "+line, max(w, 1))))
			} else {
				lines = append(lines, "  "+line)
			}
			if rows > 1 {
				lines = append(lines, mutedStyle.Render(fmt.Sprintf("    %s · %s", strings.ReplaceAll(link.Status, "_", " "), link.ID)))
			}
		}
		return lines
	})
}

func (m *Model) submitFollowUp(feedback string, save bool) {
	task := m.selected()
	if task == nil || m.revisionID != "follow:"+task.ID {
		m.revisionID = ""
		m.flash = "Task selection changed"
		return
	}
	mode := task.Mode
	if mode == "" {
		mode = config.Vibes
	}
	req := engine.Request{FollowUp: task.ID, Prompt: feedback, Branch: task.TargetBranch, Mode: mode, Delivery: task.Delivery, Backlog: save}
	if m.followWait {
		req.After = []string{task.ID}
	}
	id, err := engine.SubmitRequest(m.repo, req)
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.revisionID = ""
	m.flash = "Queued follow-up " + id
	if save {
		m.flash = "Saved follow-up " + id
	}
	m.reload()
}

func (m Model) followHint() string {
	timing := "Independent"
	if m.followWait {
		timing = "After merge"
	}
	hint := timing + " · Ctrl+O change · Enter queue · Ctrl+S save · Esc cancel"
	if m.width < 62 {
		hint = timing + " · Ctrl+O · Enter · Ctrl+S · Esc"
	}
	return hint
}
