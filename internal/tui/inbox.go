package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/store"
)

// The inbox overlays the project view. Its own cursor tracks a question or
// merge, so closing it never loses the original task, branch, or draft.
type inboxState struct {
	batch         string
	subset        []store.Decision
	items         []store.Decision
	queue         []store.DeliveryItem
	cursor        int
	open          bool
	returnFocus   int
	returnHistory *historyState
}

// Keep all decisions available to the board and filters while the
// open inbox displays a single batch.
func (i inboxState) visible() []store.Decision {
	if i.batch != "" {
		return i.subset
	}
	return i.items
}

func (m Model) visibleQueue() []store.DeliveryItem {
	rows := m.snap.DeliveryQueue()
	if m.inbox.batch != "" {
		ids := m.snap.BatchTaskIDs(m.inbox.batch)
		rows = slices.DeleteFunc(rows, func(q store.DeliveryItem) bool { return !ids[q.ParentID] })
	}
	return rows
}

func (i inboxState) length() int {
	if i.queue != nil {
		return len(i.queue)
	}
	return len(i.visible())
}

func (i inboxState) selected() store.Decision {
	if i.queue != nil {
		if i.cursor < 0 || i.cursor >= len(i.queue) {
			return store.Decision{}
		}
		q := i.queue[i.cursor]
		if q.DecisionID != "" {
			for _, d := range i.visible() {
				if d.ID == q.DecisionID {
					return d
				}
			}
		}
		return store.Decision{ID: "watch/" + q.WorkID() + "/" + q.Candidate, Kind: "watch", ParentID: q.ParentID, SubtaskID: q.SubtaskID,
			SubtaskKey: q.SubtaskKey, Title: q.Title, Branch: q.Branch, Project: q.Project, ReviewURL: q.ReviewURL,
			Message: q.Status + " · " + q.Detail(), Candidate: q.Candidate}
	}
	if i.cursor >= 0 && i.cursor < len(i.visible()) {
		return i.visible()[i.cursor]
	}
	return store.Decision{}
}

func (m *Model) refreshInbox() {
	prev := m.inbox.selected()
	m.inbox.items = m.snap.Inbox()
	m.inbox.subset = nil
	if m.inbox.batch != "" {
		ids := m.snap.BatchTaskIDs(m.inbox.batch)
		for _, d := range m.inbox.items {
			if ids[d.ParentID] {
				m.inbox.subset = append(m.inbox.subset, d)
			}
		}
	}
	if m.inbox.queue != nil {
		m.inbox.queue = m.visibleQueue()
		if idx := slices.IndexFunc(m.inbox.queue, func(q store.DeliveryItem) bool {
			return q.ParentID == prev.ParentID && q.SubtaskID == prev.SubtaskID
		}); idx >= 0 {
			m.inbox.cursor = idx
			if m.inbox.selected().ID == prev.ID {
				return
			}
		}
	} else if idx := slices.IndexFunc(m.inbox.visible(), func(d store.Decision) bool {
		return d.ID == prev.ID
	}); idx >= 0 {
		m.inbox.cursor = idx
		return
	}
	// Never swap a different approval into an open detail screen.
	if m.inbox.open && m.detail {
		m.detail, m.outputFull = false, false
		m.reviews, m.preview = nil, nil
		m.confirmPublication = ""
		m.revisionID, m.planChoice, m.childID = "", "", ""
		m.scroll = 0
	}
	m.inbox.cursor = min(m.inbox.cursor, max(0, m.inbox.length()-1))
}

func (m *Model) openInbox() {
	m.detailPath = nil
	m.inbox.returnHistory, m.history = m.history, nil
	m.inbox.open, m.inbox.returnFocus = true, m.focus
	m.focus, m.guide, m.flash = focusList, nil, ""
	m.prompt.Blur()
	m.reload()
}

func (m Model) inboxKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "o":
		if m.inbox.queue != nil {
			m.openOverlaps()
		}
	case "tab", "shift+tab":
		m.toggleQueue()
	case "esc", "i", "q":
		m.inbox.open = false
		m.inbox.batch, m.inbox.subset = "", nil
		m.inbox.queue = nil
		m.history, m.inbox.returnHistory = m.inbox.returnHistory, nil
		m.focus, m.flash = m.inbox.returnFocus, ""
		m.planChoice, m.childID = "", ""
		if m.focus == focusPrompt {
			cmd := m.prompt.Focus()
			return m, cmd
		}
	case "g":
		m.reload()
	case "j", "down":
		m.inbox.cursor = min(m.inbox.cursor+1, max(0, m.inbox.length()-1))
	case "k", "up":
		m.inbox.cursor = max(0, m.inbox.cursor-1)
	case "home":
		m.inbox.cursor = 0
	case "end":
		m.inbox.cursor = max(0, m.inbox.length()-1)
	case "enter":
		m.openDetail()
	}
	return m, nil
}

func (m *Model) toggleQueue() {
	d := m.inbox.selected()
	m.inbox.cursor = 0
	m.flash = ""
	if m.inbox.queue == nil {
		m.inbox.queue = m.visibleQueue()
		for j, row := range m.inbox.queue {
			if row.DecisionID == d.ID && d.ID != "" {
				m.inbox.cursor = j
				break
			}
		}
	} else {
		m.inbox.queue = nil
		for j, item := range m.inbox.visible() {
			if item.ID == d.ID {
				m.inbox.cursor = j
				break
			}
		}
	}
}

func decisionAge(since string) string {
	t, err := time.Parse(store.TimeLayout, since)
	if err != nil {
		return ""
	}
	elapsed := time.Since(t)
	switch {
	case elapsed < time.Minute:
		return "just now"
	case elapsed < time.Hour:
		return fmt.Sprintf("%dm", int(elapsed.Minutes()))
	case elapsed < 24*time.Hour:
		return fmt.Sprintf("%dh", int(elapsed.Hours()))
	default:
		return fmt.Sprintf("%dd", int(elapsed.Hours()/24))
	}
}

func decisionLabel(d store.Decision) string {
	switch d.Kind {
	case "publish":
		return "Publish PR"
	case "pull_request":
		if d.Action == "merge_github" {
			return "Merge PR"
		}
		return "GitHub"
	case "merge":
		return "Merge"
	case "plan":
		return "Plan"
	case "repair":
		return "Repair"
	case "conflict":
		if d.Action == "propose_fix" {
			return "Refresh fix"
		}
		return "Conflict"
	default:
		return "Question"
	}
}

// Keep room for the decision or progress even with a long requester name.
func withRequester(name, text string, width int) string {
	if name = oneLine(outputText(name)); name != "" {
		return "From " + trunc(name, max(5, min(24, width/4))) + " · " + text
	}
	return text
}

func (m Model) inboxView(width, limit int) string {
	if m.inbox.queue != nil {
		return m.queueView(width, limit)
	}
	items := m.inbox.visible()
	if len(items) == 0 {
		return titleStyle.Render(trunc("✓ All caught up · No questions or merges waiting", width))
	}
	// Collapse to one line per decision before hiding the selection.
	rows := 1
	if limit >= 4 {
		rows = 2
	}
	count := limit / rows
	start := min(max(0, m.inbox.cursor-count+1), max(0, len(items)-count))
	var lines []string
	for idx := start; idx < min(len(items), start+count); idx++ {
		d := items[idx]
		label := decisionLabel(d)
		if d.SubtaskKey != "" {
			label += " · " + oneLine(outputText(d.SubtaskKey))
		}
		label = trunc(label, max(10, width/3)) + " · " + trunc(oneLine(outputText(d.Branch)), max(6, width/4)) + " · " + oneLine(outputText(d.Title))
		if idx == m.inbox.cursor {
			lines = append(lines, selStyle.Render(fit("> "+label, width)))
		} else {
			lines = append(lines, trunc("  "+label, width))
		}
		if rows == 2 {
			msg := d.Message
			if impact := d.Impact(); impact != "" {
				msg = impact + " · " + msg
			}
			msg = withRequester(d.Requester, msg, width)
			lines = append(lines, mutedStyle.Render(trunc("    "+decisionAge(d.WaitingFrom)+" · "+oneLine(outputText(msg)), width)))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) inboxHeading() string {
	if m.inbox.batch != "" {
		label := "Needs me"
		if m.inbox.queue != nil {
			label = "Merge queue"
		}
		if n := m.inbox.length(); n > 0 {
			label += fmt.Sprintf(" · %d of %d", m.inbox.cursor+1, n)
		}
		return label + " · Batch " + m.inbox.batch
	}
	if m.inbox.queue != nil {
		if len(m.inbox.queue) == 0 {
			return "Merge queue"
		}
		return fmt.Sprintf("Merge queue · %d of %d · Estimated order", m.inbox.cursor+1, len(m.inbox.queue))
	}
	n := len(m.inbox.visible())
	if m.inbox.open && n > 0 {
		return fmt.Sprintf("Needs me · %d of %d · All branches", m.inbox.cursor+1, n)
	}
	return fmt.Sprintf("Needs me %d", n)
}

func (m Model) queueView(width, limit int) string {
	q := m.inbox.queue
	if len(q) == 0 {
		return titleStyle.Render(trunc("✓ No merges or pull requests waiting", width))
	}
	rows := 1
	if limit >= 4 {
		rows = 2
	}
	count := max(1, limit/rows)
	start := min(max(0, m.inbox.cursor-count+1), max(0, len(q)-count))
	var lines []string
	for idx := start; idx < min(len(q), start+count); idx++ {
		row := q[idx]
		status := row.Label()
		mark := "·"
		style := mutedStyle
		switch {
		case row.Position > 0:
			mark = "→"
			style = okStyle
		case row.DecisionID != "":
			mark = "!"
			style = warnStyle
		case len(row.WaitingOn) > 0:
			mark = "↳"
		case row.Project != "":
			mark = "◌"
			style = pendStyle
		}
		title := row.Title
		if row.SubtaskKey != "" {
			title = row.SubtaskKey + " · " + title
		}
		left := trunc(status, min(23, max(11, width/3)))
		if width >= 60 {
			left = fit(left, min(23, width/3))
		}
		label := mark + " " + left + "  " + oneLine(outputText(title))
		if idx == m.inbox.cursor {
			lines = append(lines, selStyle.Render(fit("> "+label, width)))
		} else {
			lines = append(lines, style.Render(trunc("  "+label, width)))
		}
		if rows == 2 {
			text := row.Branch + " · " + withRequester(row.Requester, row.Detail(), width)
			lines = append(lines, mutedStyle.Render(trunc("    "+oneLine(outputText(text)), width)))
		}
	}
	return strings.Join(lines, "\n")
}
