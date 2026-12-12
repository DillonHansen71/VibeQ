package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
)

type summaryView struct{ offset int }

// The short review can open evidence, but approval always goes back
// through the task and its current decision.
func (m Model) summaryKeypress(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.summary
	switch msg.String() {
	case "esc", "q", "v", "enter":
		m.summary = nil
	case "home":
		s.offset = 0
	case "end":
		s.offset = 1 << 30
	case "down", "j":
		s.offset++
	case "up", "k":
		s.offset = max(0, s.offset-1)
	case "pgup":
		s.offset = max(0, s.offset-max(1, m.height-6))
	case "pgdown":
		s.offset += max(1, m.height-6)
	case "d":
		if len(m.changes) > 0 {
			m.openPreview()
		}
	case "e":
		if d, ok := m.editableChange(); ok {
			m.summary = nil
			cmd := m.editLocal(d)
			return m, cmd
		}
	case "i", "o", "p", "f", "t":
		m.summary = nil
		return m.onDetailKey(msg)
	}
	return m, nil
}

func (m Model) quickReview() string {
	w := max(1, m.width)
	t := m.reviewScope(*m.selected())
	d := store.Decision{}
	if m.inbox.open {
		d = m.inbox.selected()
	} else {
		for _, item := range m.inbox.items {
			if item.ParentID == t.ID {
				d = item
				if m.childID == "" || m.childID == item.SubtaskID {
					break
				}
			}
		}
	}
	status := t.Progress()
	if m.inbox.open && d.SubtaskKey != "" {
		status = d.SubtaskKey + " · " + status
	}
	heading := []string{
		masthead("Quick review · "+oneLine(outputText(status)), w, false, 0),
		titleStyle.Render(taskName(t.Prompt)),
		ruleStyle.Render(strings.Repeat("─", w)),
	}
	action := "Esc back"
	if d.ID != "" && d.Kind != "watch" {
		if m.inbox.open {
			action = "Esc decision"
		} else {
			action = "i decision · Esc back"
		}
	}
	hint := "↑↓ scroll · o output · " + action
	if _, ok := m.editableChange(); ok {
		hint = "e request changes · " + hint
	}
	if len(m.changes) > 0 {
		hint = "d changes · " + hint
	}
	if w < 48 {
		hint = "↑↓ scroll · Esc back"
		if len(m.changes) > 0 {
			hint = "d diff · " + hint
		}
	}
	footer := []string{ruleStyle.Render(strings.Repeat("─", w)), mutedStyle.Render(shortcutHint(hint, w))}
	return panel(w, m.height, heading, footer, func(limit int) []string {
		var lines []string
		text := func(s string) {
			lines = append(lines, strings.Split(ansi.Hardwrap(ansi.Wordwrap(s, w, ""), w, true), "\n")...)
		}
		add := func(s string) { text(oneLine(outputText(s))) }
		section := func(title string) {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, titleStyle.Render(title))
		}
		guide := t.Guidance()
		if draft := d.Conflict; draft != nil && draft.Resolution != "" {
			if d.Action == "propose_fix" {
				section("Previous conflict fix")
				add(d.Message)
			} else {
				section("Proposed conflict fix · awaiting approval")
			}
			add(d.Proposal)
			if draft.Warning != "" {
				add(draft.Warning)
			}
			guide = t.FixGuidance(d.SubtaskID, draft.Resolution)
		} else {
			section("What changed")
			if outcomes := t.Outcomes(); len(outcomes) > 0 {
				for _, line := range outcomes {
					add(line)
				}
			} else {
				for _, line := range strings.Split(m.changeSummary, "\n") {
					add(line)
				}
			}
		}
		if b := t.Batch; b != nil && b.Success != "" {
			section("Requested result")
			add(b.Success)
		}
		checks := t.Checks()
		if len(checks) > 0 {
			section(t.CheckSummary())
			for _, c := range checks {
				status := c.Result()
				paint := warnStyle
				switch status {
				case "failed", "interrupted":
					paint = badStyle
				case "passed":
					paint = okStyle
				case "running":
					paint = pendStyle
				}
				text(paint.Render(fmt.Sprintf("%-11s", status)) + " " + oneLine(outputText(c.Description())))
			}
		}
		notes := []string{}
		if note := t.CheckLimit(); note != "" {
			notes = append(notes, note)
		}
		for _, g := range guide {
			if g.Note != "" {
				notes = append(notes, g.Label()+g.Note)
			}
		}
		if len(notes) > 0 {
			section("Worth checking")
			for _, note := range notes {
				add(note)
			}
		}
		first := true
		for _, g := range guide {
			if g.Try == "" {
				continue
			}
			if first {
				section("Try it · suggested by the assistant")
				first = false
			}
			add(g.Label() + g.Try)
		}
		if d.ID != "" && d.Kind != "watch" && d.Message != "" {
			section("Your next decision")
			add(d.Message)
		} else if t.Status == "complete" || t.Status == "published" {
			section("Delivery")
			add(t.Progress() + " · " + t.TargetBranch)
		}
		m.summary.offset = min(m.summary.offset, max(0, len(lines)-limit))
		if len(lines) > limit && w >= 28 {
			footer[0] = mutedStyle.Render(fmt.Sprintf("Lines %d–%d of %d", m.summary.offset+1, m.summary.offset+limit, len(lines)))
		}
		return lines[m.summary.offset:]
	})
}
