package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/store"
)

// Keep the captured window stable while the user is reading. A refresh
// explicitly replaces it. The board, inbox and details stay live.
type recapState struct {
	store.Recap
	returnFocus int
	cursor      int
	filter      int
	rows        []int
	since       string
}

func (r *recapState) selected() store.RecapItem {
	if r.cursor < 0 || r.cursor >= len(r.rows) {
		return store.RecapItem{}
	}
	return r.Updates[r.rows[r.cursor]]
}
func (r *recapState) selectRows(keep string) {
	r.rows = nil
	r.cursor = 0
	for i, item := range r.Updates {
		if r.filter == 1 && len(item.Decisions) == 0 || r.filter == 2 && !item.Finished {
			continue
		}
		if item.ID == keep {
			r.cursor = len(r.rows)
		}
		r.rows = append(r.rows, i)
	}
}

func (m *Model) openRecap() {
	m.recap = &recapState{returnFocus: m.focus}
	m.focus, m.guide, m.flash = focusList, nil, ""
	m.prompt.Blur()
	m.loadRecap(false)
}

func (m *Model) loadRecap(mark bool) {
	r := m.recap
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	if mark {
		if err := st.MarkSeen(r.Cursor); err != nil {
			m.flash = err.Error()
			return
		}
		r.filter = 0
	}
	pos, err := st.ReadingPosition()
	if err != nil {
		m.flash = err.Error()
		return
	}
	window, err := st.RecapAfter(pos.Seen)
	if err != nil {
		m.flash = err.Error()
		return
	}
	id := r.selected().ID
	r.Recap = window
	r.since = "All recorded activity"
	if date, err := time.Parse(store.TimeLayout, pos.SeenAt); err == nil {
		r.since = "Last seen " + date.Local().Format("Jan 2 · 3:04 PM")
	}
	r.selectRows(id)
	m.flash = ""
	if mark {
		m.flash = "Marked seen · Open decisions stay in Needs me"
	}
	m.reload()
}

func (m Model) recapKey(key string) (tea.Model, tea.Cmd) {
	r := m.recap
	switch key {
	case "q", "esc", "n":
		m.recap, m.focus, m.flash = nil, r.returnFocus, ""
		if m.focus == focusPrompt {
			return m, m.prompt.Focus()
		}
	case "up", "k", "down", "j", "home", "end", "pgup", "pgdown":
		step := max(1, (m.height-6)/3)
		switch key {
		case "up", "k":
			r.cursor--
		case "down", "j":
			r.cursor++
		case "home":
			r.cursor = 0
		case "end":
			r.cursor = len(r.rows) - 1
		case "pgup":
			r.cursor -= step
		case "pgdown":
			r.cursor += step
		}
		r.cursor = max(0, min(r.cursor, len(r.rows)-1))
	case "tab", "shift+tab":
		dir := 1
		if key == "shift+tab" {
			dir = -1
		}
		r.filter = (r.filter + dir + 3) % 3
		r.selectRows(r.selected().ID)
		m.flash = ""
	case "g":
		m.loadRecap(false)
	case "m":
		if r.filter != 0 {
			m.flash = "Switch to All before marking these updates seen."
		} else if len(r.rows) > 0 {
			m.loadRecap(true)
		}
	case "i":
		m.openInbox()
	case "enter":
		row := r.selected()
		if row.ID == "" {
			return m, nil
		}
		m.reload()
		if len(row.Decisions) == 0 {
			m.openDetail()
			return m, nil
		}
		// Open only the decision on the displayed card. Do not switch to an
		// unrelated approval if the original one was answered elsewhere.
		if index := slices.IndexFunc(m.inbox.items, func(d store.Decision) bool { return d.ID == row.Decisions[0].ID }); index >= 0 {
			m.inbox.cursor, m.inbox.open, m.inbox.returnFocus = index, true, focusList
			m.openDetail()
		} else {
			m.loadRecap(false)
			m.flash = "That decision changed · Recap refreshed"
		}
	}
	return m, nil
}

func (m Model) recapView() string {
	r := m.recap
	w := max(1, m.width)
	heading := []string{masthead("Since I left", w, false, 0)}
	if w >= 52 {
		heading[0] = masthead("Since I left · "+r.since, w, false, 0)
	}
	labels := []string{fmt.Sprintf("All %d", len(r.Updates)), fmt.Sprintf("Decisions %d", r.Decisions), fmt.Sprintf("Finished %d", r.Finished)}
	if w < 38 {
		labels = []string{"All", "Decisions", "Finished"}
	}
	for i, s := range labels {
		if i == r.filter {
			labels[i] = titleStyle.Render("[" + s + "]")
		} else {
			labels[i] = mutedStyle.Render(s)
		}
	}
	heading = append(heading, strings.Join(labels, "  "), ruleStyle.Render(strings.Repeat("─", w)))
	hint := "↑↓ choose · Enter open · Tab filter · m mark seen · i Needs me · g refresh · Esc"
	if w < 80 {
		hint = "Enter open · m mark seen · Tab filter · g refresh · Esc"
	}
	if w < 55 {
		hint = "Enter · m seen · Tab · g · Esc"
	}
	if len(r.Updates) == 0 {
		hint = "i Needs me · g refresh · Esc back"
	}
	info := ""
	if row := r.selected(); row.ID != "" {
		info = fmt.Sprintf("%d/%d · %s · %s", r.cursor+1, len(r.rows), row.Branch, row.Assignee)
		if row.Requester != "" {
			info += " · From " + row.Requester
		}
	}
	switch {
	case m.reading.Latest > r.Cursor:
		info = "New activity · g refresh"
	case m.reading.Seen > r.After:
		info = "Marked seen elsewhere · g refresh"
	case m.flash != "":
		info = m.flash
	}
	footer := []string{ruleStyle.Render(strings.Repeat("─", w)), titleStyle.Render(oneLine(outputText(info))), mutedStyle.Render(shortcutHint(hint, w))}
	return panel(w, m.height, heading, footer, func(limit int) []string {
		if len(r.rows) == 0 {
			if m.reading.Latest > r.Cursor {
				return []string{titleStyle.Render("New activity"), "Press g to see the latest updates."}
			}
			if r.filter != 0 {
				return []string{"No updates in this view · Tab to switch"}
			}
			return []string{titleStyle.Render("✓ All caught up"), "Press g to refresh as work progresses.", mutedStyle.Render("Press i for questions or approvals still waiting.")}
		}
		linesPer := 1
		if limit >= 4 {
			linesPer = 2
		}
		if limit >= 9 {
			linesPer = 3
		}
		count := max(1, limit/linesPer)
		start := max(0, min(r.cursor-count/2, len(r.rows)-count))
		var lines []string
		for i := start; i < min(start+count, len(r.rows)); i++ {
			item := r.Updates[r.rows[i]]
			status := taskMark(item.Status) + " " + item.Progress
			style := pendStyle
			if item.Finished {
				style = okStyle
			}
			if len(item.Decisions) > 0 {
				status = "◆ " + decisionLabel(item.Decisions[0])
				style = warnStyle
				if len(item.Decisions) > 1 {
					status += fmt.Sprintf(" +%d", len(item.Decisions)-1)
				}
			}
			status = trunc(oneLine(outputText(status)), min(22, max(8, w/3)))
			title := oneLine(outputText(item.Title))
			if i == r.cursor {
				lines = append(lines, selStyle.Render(fit("> "+status+" · "+title, w)))
			} else {
				lines = append(lines, "  "+style.Render(status)+" · "+title)
			}
			if linesPer >= 2 {
				lines = append(lines, mutedStyle.Render("    "+decisionAge(item.Last.At)+" · "+oneLine(outputText(item.Highlight()))))
			}
			if linesPer == 3 {
				text := item.Assignee + " · " + item.Branch
				if item.Requester != "" {
					text = item.Requester + " → " + text
				}
				if item.Failed > 0 {
					text += fmt.Sprintf(" · Failed steps %d", item.Failed)
				}
				lines = append(lines, mutedStyle.Render("    "+oneLine(outputText(text))))
			}
		}
		return lines
	})
}
