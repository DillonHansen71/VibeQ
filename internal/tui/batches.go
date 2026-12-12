package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/engine"
	"vibeq/internal/store"
)

type batchBrowser struct {
	group, selected, message    string
	confirm, fromList, fromTask bool
	returnFocus                 int
}

func batchProgress(g store.BatchGroup) string {
	status := fmt.Sprintf("%d/%d done · %d saved · %s", g.Done, len(g.Tasks)-g.Cancelled, g.Saved, counted(g.Decisions, "decision"))
	if g.Paused > 0 {
		status += fmt.Sprintf(" · %d paused", g.Paused)
	}
	if g.Cancelled > 0 {
		status += fmt.Sprintf(" · %d cancelled", g.Cancelled)
	}
	return status
}

func (m *Model) openBatches(id string) {
	b := &batchBrowser{group: id, returnFocus: m.focus, fromList: id == ""}
	if m.detail {
		b.fromTask = true
		if t := m.selected(); t != nil {
			b.selected = t.ID
		}
	}
	m.batches = b
	m.detail, m.guide, m.flash = false, nil, ""
	m.focus = focusList
	m.prompt.Blur()
	m.reload()
}

type batchRow struct{ id, label, detail string }

func (m Model) batchRows() (rows []batchRow, current store.BatchGroup, focus int) {
	b := m.batches
	for _, g := range m.snap.BatchGroups(store.CountDecisions(m.inbox.items)) {
		if b.group == "" {
			first := g.Tasks[0]
			name := taskName(first.Prompt)
			if len(g.Tasks) > 1 {
				name += fmt.Sprintf(" + %d more", len(g.Tasks)-1)
			}
			label := batchProgress(g) + " · " + first.TargetBranch + " · " + g.ID
			rows = append(rows, batchRow{g.ID, name, withRequester(first.Requester, label, m.width)})
		} else if b.group == g.ID {
			current = g
			for _, t := range g.Tasks {
				rows = append(rows, batchRow{t.ID, fmt.Sprintf("%2d  %s", t.Batch.Position, taskName(t.Prompt)), queueProgress(t) + " · " + t.Assignee() + " · " + t.TargetBranch})
			}
			break
		}
	}
	for i, r := range rows {
		if r.id == b.selected {
			focus = i
			break
		}
	}
	return
}

func (m Model) batchBrowserKey(key string) (tea.Model, tea.Cmd) {
	b := m.batches
	rows, g, i := m.batchRows()
	b.message = ""
	if b.confirm {
		switch key {
		case "enter":
			n, err := engine.StartBatch(m.repo, b.group)
			b.confirm = false
			if err != nil {
				b.message = err.Error()
			} else {
				b.message = "Started " + counted(n, "saved request")
				m.reload()
			}
		case "q", "esc":
			b.confirm = false
		}
		return m, nil
	}
	switch key {
	case "q", "esc":
		if b.group != "" && b.fromList {
			b.selected, b.group = b.group, ""
			return m, nil
		}
		m.batches, m.focus = nil, b.returnFocus
		if b.fromTask {
			m.openDetail()
		} else if m.focus == focusPrompt {
			cmd := m.prompt.Focus()
			return m, cmd
		}
		return m, nil
	case "s":
		if g.Saved > 0 {
			b.confirm = true
		} else if b.group == "" {
			b.message = "Open a batch to start its saved cards."
		} else {
			b.message = "No saved requests left to start."
		}
	case "j", "down":
		i = min(i+1, len(rows)-1)
	case "k", "up":
		i = max(0, i-1)
	case "home":
		i = 0
	case "end":
		i = len(rows) - 1
	case "g":
		m.reload()
	case "i":
		if len(rows) == 0 {
			return m, nil
		}
		group := b.group
		if group == "" {
			group, b.selected = rows[i].id, rows[i].id
		}
		m.inbox.batch = group
		m.inbox.cursor = 0
		m.openInbox()
		if index := slices.IndexFunc(m.inbox.visible(), func(d store.Decision) bool { return d.ParentID == b.selected }); index >= 0 {
			m.inbox.cursor = index
		}
		return m, nil
	case "enter":
		if len(rows) == 0 {
			return m, nil
		}
		if b.group == "" {
			b.group, b.selected = rows[i].id, ""
			return m, nil
		}
		b.selected = rows[i].id
		m.openDetail()
		return m, nil
	}
	if len(rows) > 0 {
		b.selected = rows[i].id
	}
	return m, nil
}

func (m Model) batchesView() string {
	b := m.batches
	rows, g, i := m.batchRows()
	w, h := max(1, m.width), m.height
	title := fmt.Sprintf("Batches · %d", len(rows))
	help := "↑↓ choose · Enter open batch · i batch decisions · Esc back"
	status := "Newest first · Use /batch to create a new list"
	empty := "No batches yet. Paste a list into /batch to begin."
	if b.group != "" {
		title = "Batch " + b.group + " · " + batchProgress(g)
		status = "Cards are shown in their original order."
		if len(g.Tasks) > 0 {
			status = withRequester(g.Tasks[0].Requester, status, w)
		}
		help = "↑↓ choose · Enter open · s start saved · i batch decisions · Esc back"
		empty = "This batch is unavailable."
	}
	if b.message != "" {
		status = b.message
	}
	if b.confirm {
		status = "Start the " + counted(g.Saved, "saved request") + " in this batch?"
		help = "Enter start saved cards · Esc cancel"
	}
	if w < 53 && !b.confirm {
		help = shortcuts(w, "Enter open", "i decisions", "s start", "Esc back")
	}
	top := []string{masthead(title, w, false, 0), pendStyle.Render(oneLine(outputText(status))), ruleStyle.Render(strings.Repeat("─", w))}
	footer := []string{ruleStyle.Render(strings.Repeat("─", w)), mutedStyle.Render(shortcutHint(help, w))}
	return panel(w, h, top, footer, func(limit int) []string {
		if len(rows) == 0 {
			return []string{empty}
		}
		n := max(1, limit/2)
		start := max(0, min(i-n/2, len(rows)-n))
		var lines []string
		for j := start; j < min(len(rows), start+n); j++ {
			r := rows[j]
			if j == i {
				lines = append(lines, selStyle.Render(fit("> "+r.label, w)))
			} else {
				lines = append(lines, "  "+r.label)
			}
			lines = append(lines, mutedStyle.Render("    "+oneLine(outputText(r.detail))))
		}
		return lines
	})
}
