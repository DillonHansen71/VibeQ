package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"vibeq/internal/store"
)

// Keep the order and row offsets together. Only the visible rows need
// terminal formatting, elapsed times, or names from the saved team.
type browseLayout struct {
	total int
	lines []browseLine
	at    []int
}
type browseLine struct {
	task              *store.Task
	index             int
	heading, question string
}

func (m *Model) addCard(t *store.Task) {
	m.layout.at = append(m.layout.at, len(m.layout.lines))
	m.layout.lines = append(m.layout.lines, browseLine{task: t, index: len(m.order)})
	m.order = append(m.order, t.ID)
}

func (m *Model) arrangeCards(keep string) {
	m.order = nil
	m.layout = browseLayout{}
	tasks := m.filteredTasks()
	for i := range m.snap.Tasks {
		if m.snap.Tasks[i].Status != "cancelled" {
			m.layout.total++
		}
	}
	if m.board != nil {
		m.boardOrder(tasks)
	} else {
		m.listOrder(tasks)
	}
	if idx := slices.Index(m.order, keep); idx >= 0 {
		m.cursor = idx
	} else {
		m.cursor = max(0, min(m.cursor, len(m.order)-1))
	}
}

func (m *Model) listOrder(tasks []*store.Task) {
	rank := map[string]int{"needs_input": 0, "running": 1, "merge_pending": 2, "review": 3, "queued": 4, "backlog": 5, "paused": 6, "published": 7, "complete": 8, "failed": 9}
	slices.SortStableFunc(tasks, func(a, b *store.Task) int {
		if a.TargetBranch != b.TargetBranch {
			if a.TargetBranch == m.branch {
				return -1
			}
			if b.TargetBranch == m.branch {
				return 1
			}
			return strings.Compare(a.TargetBranch, b.TargetBranch)
		}
		key := groupKey(a.Parent)
		if n := rank[key] - rank[groupKey(b.Parent)]; n != 0 {
			return n
		}
		if key == "queued" || key == "paused" || key == "backlog" {
			return store.CompareQueue(a.Parent, b.Parent)
		}
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	questions := make(map[string][]string)
	for _, in := range m.snap.Inputs {
		if in.AwaitingReply() {
			questions[in.ParentID] = append(questions[in.ParentID], in.Summary)
		}
	}
	for i, t := range tasks {
		if i == 0 || t.TargetBranch != tasks[i-1].TargetBranch {
			m.layout.lines = append(m.layout.lines, browseLine{heading: t.TargetBranch})
		}
		m.addCard(t)
		if t.NeedsInput {
			for _, q := range questions[t.ID] {
				m.layout.lines = append(m.layout.lines, browseLine{question: q})
			}
		}
	}
}

func (m Model) visibleCards(width, limit int) string {
	if limit < 1 || len(m.layout.lines) == 0 {
		return ""
	}
	row := m.layout.at[m.cursor]
	start := max(0, min(row-limit/2, len(m.layout.lines)-limit))
	lines := make([]string, 0, limit)
	end := min(len(m.layout.lines), start+limit)
	if limit >= 3 && start > 0 && m.layout.lines[start].heading == "" {
		// Pin the stage or branch while scrolling a long group.
		heading := start - 1
		for heading > 0 && m.layout.lines[heading].heading == "" {
			heading--
		}
		if m.layout.lines[start+1].heading == "" && start < row {
			lines = append(lines, m.sectionHeading(m.layout.lines[heading].heading, width, true))
			start++
		}
	}
	for _, r := range m.layout.lines[start:end] {
		var line string
		switch {
		case r.task == nil && r.heading != "":
			line = m.sectionHeading(r.heading, width, len(lines) == 0)
		case r.task == nil:
			line = badStyle.Render(trunc("      "+oneLine(outputText(r.question)), width))
		case m.board != nil:
			line = m.compactCard(r.task, width, r.index == m.cursor)
		default:
			line = m.listCard(r.task, width, r.index == m.cursor)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (m Model) listView(width, limit int) string {
	if len(m.order) == 0 {
		return m.emptyProject(width, limit)
	}
	return m.visibleCards(width, limit)
}

func (m Model) listCard(task *store.Task, width int, active bool) string {
	key := groupKey(task.Parent)
	mark := taskMark(key)
	name := trunc(taskName(task.Prompt), width/2)
	line := "    " + colorStatus(key).Render(mark) + " " + name
	meta := statusLabel(key)
	if task.WaitingForAssistant || task.Hosted() || task.Call != nil && task.Call.Waiting() || len(task.Prerequisites) > 0 || task.Manageable() && task.Priority != "normal" {
		meta = oneLine(outputText(queueProgress(task)))
	}
	if d := age(task.Parent); d != "" {
		meta += "  " + d
	}
	if tok := tokensOf(*task); tok > 0 {
		meta += fmt.Sprintf("  %d tok", tok)
	}
	if active && m.focus == focusList {
		return selStyle.Render(fit("> "+mark+" "+name+"  "+meta, width))
	}
	gap := max(1, width-lipgloss.Width(line)-lipgloss.Width(meta)-2)
	return trunc(line+strings.Repeat(" ", gap)+mutedStyle.Render(meta), width)
}

// Never leave half a shortcut at the right edge of a small terminal.
func shortcuts(width int, keys ...string) string {
	var line string
	for _, key := range keys {
		if key == "" {
			continue
		}
		candidate := key
		if line != "" {
			candidate = line + " · " + key
		}
		if lipgloss.Width(candidate) <= width {
			line = candidate
		}
	}
	if line == "" && len(keys) > 0 {
		return trunc(keys[0], width)
	}
	return line
}

// Keep the exit visible and omit whole shortcuts instead of showing a
// partial instruction such as "Enter trust edits without…".
func shortcutHint(hint string, width int) string {
	if lipgloss.Width(hint) <= width {
		return hint
	}
	keys := strings.Split(hint, " · ")
	i := slices.IndexFunc(keys, func(s string) bool { return s == "Esc" || strings.HasPrefix(s, "Esc ") })
	if i == -1 {
		return shortcuts(width, keys...)
	}
	back := keys[i]
	keys = slices.Delete(keys, i, i+1)
	if lipgloss.Width(back) > width || len(keys) > 0 && lipgloss.Width(keys[0]+" · "+back) > width {
		back = "Esc"
	}
	space := width - lipgloss.Width(" · "+back)
	var visible []string
	for _, key := range keys {
		if key != "" && lipgloss.Width(key) <= space {
			visible = append(visible, key)
			space -= lipgloss.Width(key + " · ")
		}
	}
	if width < 3 {
		return ""
	}
	return strings.Join(append(visible, back), " · ")
}

// Task details have a second line available when no text is being
// entered. Use it for shortcuts without displacing any task content.
func detailHints(hint string, width int) (string, string) {
	if lipgloss.Width(hint) <= width {
		return "", hint
	}
	keys := strings.Split(hint, " · ")
	first := ""
	for len(keys) > 1 && !strings.HasPrefix(keys[0], "Esc") {
		next := keys[0]
		if first != "" {
			next = first + " · " + next
		}
		if lipgloss.Width(next) > width {
			break
		}
		first, keys = next, keys[1:]
	}
	return first, shortcutHint(strings.Join(keys, " · "), width)
}

func (m Model) browseKeys() string {
	toggle, arrows := "b board", "↑↓ move"
	if m.board != nil {
		toggle, arrows = "b list", "↑↓←→ move"
	}
	var keys []string
	if m.filter.active() {
		keys = append(keys, "Esc clear")
	}
	if len(m.order) > 0 {
		keys = append(keys, "Enter open")
	}
	if t := m.selected(); t != nil {
		switch t.Status {
		case "backlog":
			keys = append(keys, "s start", "z manage")
		case "paused":
			keys = append(keys, "z manage or resume")
		case "queued":
			if t.Manageable() {
				keys = append(keys, "z manage")
			}
		}
	}
	keys = append(keys, "f filter", "? help", "Tab prompt", toggle, "i Needs me", arrows)
	if t := m.selected(); t != nil && t.Manageable() {
		keys = append(keys, "w start after")
	}
	keys = append(keys, "Ctrl+F find")
	return shortcuts(m.width, keys...)
}

func (m Model) sectionHeading(name string, width int, first bool) string {
	name = oneLine(outputText(name))
	if m.board == nil || !first || width < 67 {
		return titleStyle.Render(trunc(name, width))
	}
	c := boardWidths(width)
	return titleStyle.Render(fit(name, c.name)) + " " + mutedStyle.Render(fit("From → Assistant", c.by)+" "+fit("Branch", c.branch)+" Status")
}
