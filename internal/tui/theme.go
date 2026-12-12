package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"vibeq/internal/store"
)

// The open corner gives the level meter its Q tail. Keep all frames three
// cells wide so a refresh never shifts the project name or the task list.
var meterFrames = [...]string{"▂▆▄", "▃▅▄", "▄▅▃", "▃▆▃"}

func ink(light, dark string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: light, Dark: dark})
}

var (
	titleStyle = ink("#14675c", "#96e8cf").Bold(true)
	meterStyle = ink("#99521e", "#ffb27e")
	mutedStyle = ink("#515f66", "#a5b7ba")
	warnStyle  = meterStyle
	badStyle   = ink("#a33749", "#ffa0a8")
	okStyle    = ink("#176650", "#96e8bb")
	pendStyle  = ink("#56599a", "#c3bafa")
	selStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#103d36", Dark: "#c5f5e6"}).Background(lipgloss.AdaptiveColor{Light: "#c9ece2", Dark: "#264b47"})
	ruleStyle  = ink("#798c91", "#50666d")
)

func masthead(context string, width int, expanded bool, frame int) string {
	meter := meterStyle.Render(meterFrames[frame])
	word := titleStyle.Render("VibeQ")
	if !expanded {
		return trunc(meter+" "+word+"  "+context, width)
	}
	return strings.Join([]string{
		titleStyle.Render("╭─────╮") + "  " + word,
		titleStyle.Render("│ ") + meter + titleStyle.Render(" │") + "  " + trunc(context, width-9),
		titleStyle.Render("╰─────╲"),
	}, "\n")
}

func activeTask(task store.Task) bool {
	if task.NeedsInput || task.Status != "running" {
		return false
	}
	if len(task.Subtasks) == 0 {
		return true
	}
	for _, sub := range task.Subtasks {
		if sub.Status == "running" && !sub.NeedsInput && !sub.Held {
			return true
		}
	}
	return false
}

func (m *Model) advanceMeter() {
	if m.motion && !m.detail && m.guide == nil && m.setup == nil && m.slashMenu() == nil {
		for _, task := range m.snap.Tasks {
			if activeTask(task) {
				m.frame = (m.frame + 1) % len(meterFrames)
				return
			}
		}
	}
	m.frame = 0
}

func taskMark(key string) string {
	switch key {
	case "complete", "published":
		return "✓"
	case "needs_input":
		return "◆"
	case "failed":
		return "×"
	case "paused":
		return "Ⅱ"
	case "cancelled":
		return "×"
	case "backlog":
		return "◇"
	case "queued":
		return "○"
	default:
		return "●"
	}
}
