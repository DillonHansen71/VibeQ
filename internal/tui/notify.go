package tui

import (
	"context"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/alerts"
)

var notificationChoices = []alerts.Mode{alerts.Off, alerts.Decisions, alerts.All}

type notifyState struct {
	current alerts.Settings
	cursor  int
	message string
	testing bool
}
type alertTestResult struct {
	editor *notifyState
	err    error
}

func (m *Model) openNotifications() {
	setting, err := alerts.Read(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.notifications = &notifyState{current: setting, cursor: max(0, slices.Index(notificationChoices, setting.Mode))}
	m.flash, m.guide = "", nil
}

func (s *notifyState) update(repo string) {
	current, err := alerts.Read(repo)
	if err != nil {
		s.message = err.Error()
		return
	}
	if s.current.Version != current.Version {
		s.message = "Settings changed elsewhere. Reopen /notify."
		return
	}
	s.current = current
}
func (m Model) notifyKey(key string) (tea.Model, tea.Cmd) {
	s := m.notifications
	switch key {
	case "esc", "q":
		m.notifications = nil
	case "up", "k":
		s.cursor = max(0, s.cursor-1)
	case "down", "j":
		s.cursor = min(len(notificationChoices)-1, s.cursor+1)
	case "enter":
		p, err := alerts.Save(m.repo, s.current.Version, notificationChoices[s.cursor])
		if err != nil {
			s.message = err.Error()
			return m, nil
		}
		m.flash, m.notifications = "Desktop alerts · "+p.Mode.Label(), nil
	case "t":
		if !s.testing {
			s.testing = true
			s.message = "Sending one test alert…"
			return m, func() tea.Msg { return alertTestResult{s, alerts.Test(context.Background())} }
		}
	}
	return m, nil
}

func (s *notifyState) view(width, height int) string {
	w := max(1, width)
	hint := "↑↓ choose · Enter save · t send test alert · Esc cancel"
	if w < 56 {
		hint = "Enter save · t test · Esc back"
	}
	if w < 30 {
		hint = "Enter · t test · Esc"
	}
	heading := []string{masthead("Desktop alerts", w, false, 0)}
	if height >= 8 {
		heading = append(heading, mutedStyle.Render("Current · "+s.current.Mode.Label()))
		if height > 12 {
			heading = append(heading, "")
		}
	}
	footer := []string{mutedStyle.Render(shortcutHint(hint, w))}
	if s.message != "" && height > 4 {
		msg := strings.Split(ansi.Hardwrap(ansi.Wordwrap(oneLine(outputText(s.message)), w, ""), w, true), "\n")
		var lines []string
		for _, line := range msg[:min(len(msg), max(1, height/3))] {
			lines = append(lines, warnStyle.Render(line))
		}
		footer = append(lines, footer...)
	}
	return panel(w, height, heading, footer, func(limit int) []string {
		var lines []string
		start := max(0, min(s.cursor-limit+1, len(notificationChoices)-limit))
		for i := start; i < len(notificationChoices); i++ {
			mode := notificationChoices[i]
			label := mode.Label()
			if w < 29 && mode == alerts.All {
				label = "Decisions + done"
			}
			if i == s.cursor {
				lines = append(lines, selStyle.Render(fit("> "+label, w)))
			} else {
				lines = append(lines, "  "+label)
			}
		}
		note := func(text string) {
			wrapped := ansi.Hardwrap(ansi.Wordwrap(oneLine(outputText(text)), w, ""), w, true)
			lines = append(lines, strings.Split(wrapped, "\n")...)
		}
		if limit > 5 {
			lines = append(lines, "")
		}
		switch notificationChoices[s.cursor] {
		case alerts.Off:
			note("Catch up in /recap whenever you open VibeQ.")
		case alerts.Decisions:
			note("Let me know when a question, plan, conflict or delivery needs my attention.")
		case alerts.All:
			note("Include decisions and tell me when a request reaches its chosen finish line.")
		}
		if s.current.Issue != "" {
			lines = append(lines, warnStyle.Render("Delivery paused"))
			note(s.current.Issue)
			note("The worker will retry while there are new updates.")
		} else if !s.current.LastSent.IsZero() {
			note("Last alert · " + s.current.LastSent.Local().Format("Jan 2 · 3:04 PM"))
		}
		lines = append(lines, "", titleStyle.Render("What appears on the desktop"))
		note("2 decisions waiting · 1 request finished")
		note("Open /recap in VibeQ.")
		lines = append(lines, "")
		note("Only counts are shared with the desktop. The project worker groups new activity, even after you close the terminal.")
		return lines
	})
}
