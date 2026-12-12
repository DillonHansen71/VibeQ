package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

// The first screen uses the same settings as the next single request.
// Batches and bot connections have their own explicit review choices.
func (m Model) emptyProject(width, limit int) string {
	w := max(1, width)
	var lines []string
	add := func(text string) {
		lines = append(lines, strings.Split(ansi.Hardwrap(ansi.Wordwrap(text, w, ""), w, true), "\n")...)
	}
	choice := func(key, action string) string {
		return titleStyle.Render(fit(key, 9)) + action
	}
	heading := "No tasks yet"
	if len(m.snap.Tasks) > 0 {
		heading = "No tasks on the board"
	}
	if m.focus == focusList {
		heading = "Tab to type · " + heading
	}
	add(titleStyle.Render(heading))
	if m.needsSetup {
		add(choice("/setup", "Choose your assistants to get started"))
	} else if len(m.snap.Tasks) > 0 {
		add(choice("/manage", "Review or restore cancelled requests"))
	}
	if width >= 50 {
		add("Try “Let people choose weekly emails in Settings.”")
	} else {
		add("Try “Add weekly emails.”")
	}
	if !m.needsSetup {
		if limit >= 9 {
			lines = append(lines, "")
		}
		plan := "Work starts after planning."
		if m.mode == config.Vibes {
			plan = "You approve the plan first."
		}
		merge := "You approve each merge."
		switch {
		case m.delivery == store.DeliverReview:
			merge = "You approve publication for review."
		case m.delivery == store.DeliverGitHub:
			merge = "You approve publication, then wait for GitHub merges."
		case m.mode == config.VibeMax:
			merge = "Changes merge automatically."
		case m.queue.AutoMerge:
			merge = "Changes merge automatically after checks."
		}
		if m.mode == config.VibeMax {
			plan = "Review and checks are skipped."
			add(warnStyle.Render(plan + " " + merge))
		} else {
			add(mutedStyle.Render(plan + " " + merge))
		}
	}
	if limit >= 9 {
		lines = append(lines, "")
	}
	add(choice("Ctrl+S", "Save a request for later"))
	add(choice("/batch", "Turn a list into requests"))
	add(choice("/assign", "Choose who works on the next request"))
	add(choice("/mode", "Choose when work starts"))
	if m.mode != config.VibeMax && (m.delivery == "" || m.delivery == "local") {
		add(choice("/merge", "Choose when to approve changes"))
	}
	add(choice("/bots", "Let a bot delegate work"))
	return strings.Join(lines[:min(max(0, limit), len(lines))], "\n")
}
