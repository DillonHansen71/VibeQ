package tui

import (
	"fmt"
	"strings"
)

type choiceRow struct{ label, detail string }

func renderChoiceRows(rows []choiceRow, cursor, width, limit int) []string {
	n := max(1, limit/2)
	start := max(0, min(cursor-n/2, len(rows)-n))
	lines := make([]string, 0, 2*n)
	for i := start; i < min(start+n, len(rows)); i++ {
		label := oneLine(outputText(rows[i].label))
		if i == cursor {
			lines = append(lines, selStyle.Render(fit("> "+label, width)))
		} else {
			lines = append(lines, "  "+label)
		}
		lines = append(lines, mutedStyle.Render("    "+oneLine(outputText(rows[i].detail))))
	}
	return lines
}

func (m Model) manageView() string {
	s := m.manager
	w, h := max(1, m.width), m.height
	title := "Manage request"
	hint := "↑↓ choose · Enter select · Esc back"
	var info []string
	var rows []choiceRow
	cursor := s.option
	status := "Choose an action before work starts."
	if s.page == chooseTask {
		title = "Manage requests"
		waiting, archived := fmt.Sprintf("Not started %d", len(s.pending)), fmt.Sprintf("Cancelled %d", len(s.cancelled))
		if s.archived {
			archived = "[" + archived + "]"
		} else {
			waiting = "[" + waiting + "]"
		}
		info = []string{titleStyle.Render(waiting + "   " + archived)}
		status = "Ready first, then waiting, saved and paused · All branches"
		if s.archived {
			status = "Open a cancelled request to restore it to Backlog."
		}
		cursor = s.row
		for _, t := range s.rows() {
			rows = append(rows, choiceRow{taskName(t.Prompt), managerTitle(t)})
		}
		hint = "↑↓ choose · Enter manage · Tab switch list · g refresh · Esc back"
		if w < 64 {
			hint = "Enter open · Tab switch · g refresh · Esc"
		}
	} else {
		t := s.task
		info = []string{
			titleStyle.Render(taskName(t.Prompt)),
			mutedStyle.Render(oneLine(outputText(managerTitle(t)))),
		}
		if t.Requester != "" {
			info = append(info, mutedStyle.Render("Requested by "+oneLine(outputText(t.Requester))))
		}
		switch s.page {
		case chooseAction:
			names := map[string]string{"pause": "Pause", "start": "Start now", "resume": "Resume", "priority": "Set priority", "assign": "Change assistant", "cancel": "Cancel request", "restore": "Restore to Backlog"}
			for _, o := range s.options {
				rows = append(rows, choiceRow{names[o.value], o.description})
			}
		case chooseRole:
			title = "Choose an assistant"
			status = "Only the assignment changes. Reviews and checks stay the same."
			for _, o := range s.options {
				name := displayedRole(o.value)
				if o.value == "auto" {
					name = "Let VibeQ assign"
				}
				if o.value == "project" {
					name = "Project routing"
				}
				rows = append(rows, choiceRow{name, o.description})
			}
		case choosePriority:
			title = "Choose priority"
			status = "Running work continues. Approvals and waits stay in place."
			for _, o := range s.options {
				label := map[string]string{"low": "Low", "normal": "Normal", "high": "High"}[o.value]
				rows = append(rows, choiceRow{label, o.description})
			}
		case confirmCancel:
			title = "Cancel this request?"
			hint = "c confirm cancellation · Esc keep request"
			if w < 41 {
				hint = "c cancel · Esc keep"
			}
			status = "Its history will stay available."
		}
	}
	heading := append([]string{masthead(title, w, false, 0)}, info...)
	heading = append(heading, ruleStyle.Render(strings.Repeat("─", w)))
	note := mutedStyle.Render(status)
	if s.message != "" {
		note = pendStyle.Render(oneLine(outputText(s.message)))
	}
	footer := []string{ruleStyle.Render(strings.Repeat("─", w)), note, mutedStyle.Render(shortcutHint(hint, w))}
	return panel(w, h, heading, footer, func(limit int) []string {
		if s.page == confirmCancel {
			return []string{warnStyle.Render("Remove this card from the board?"), "It will stay in Cancelled under /manage.", "Restoring it puts it in Backlog."}
		}
		if len(rows) == 0 {
			if s.archived {
				return []string{"No cancelled requests."}
			}
			return []string{"No requests waiting to start.", "Save a request with Ctrl+S to manage it here."}
		}
		return renderChoiceRows(rows, cursor, w, limit)
	})
}
