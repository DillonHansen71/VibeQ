package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func (p *limitsScreen) view(width, height, parallel int) string {
	w := max(1, width)
	if p.editing {
		return p.editor(w, height)
	}
	name := "Assistant limits"
	hint := "Enter edit · Tab activity"
	count := len(p.loads)
	if p.showCalls {
		name = "Assistant activity"
		hint = "Enter task · Tab limits"
		count = len(p.calls)
	}
	running := 0
	for _, a := range p.loads {
		running += a.Running
	}
	line := fmt.Sprintf("%d running · %d waiting · Project allows %s at a time", running, len(p.calls)-running, counted(parallel, "task"))
	if w < 58 {
		line = fmt.Sprintf("%d running · %d waiting", running, len(p.calls)-running)
	}
	if p.showCalls && count == 0 {
		hint = "Tab limits"
	}
	header := []string{masthead(name, w, false, 0), mutedStyle.Render(line)}
	footer := []string{mutedStyle.Render(shortcuts(w, hint, "Esc back", "↑↓ move", "g refresh"))}
	if p.message != "" {
		footer = append([]string{warnStyle.Render(p.message)}, footer...)
	}
	return panel(w, height, header, footer, func(limit int) []string {
		if count == 0 {
			if p.showCalls {
				return []string{"No assistant calls right now.", mutedStyle.Render("Press Tab to choose limits.")}
			}
			return []string{"Choose your assistants in /setup first."}
		}
		per := 1
		if limit >= 4 {
			per = 2
		}
		if limit >= 12 && w >= 50 {
			per = 3
		}
		visible := max(1, limit/per)
		i := p.index(p.showCalls)
		start := max(0, min(i-visible/2, count-visible))
		var rows []string
		for j := start; j < min(start+visible, count); j++ {
			var label, detail string
			if p.showCalls {
				c := p.calls[j]
				label = limitName(c.Name) + " · " + p.titles[c.Task]
				detail = callTime(c, time.Now()) + " · " + stepLabel(c.Step) + " · " + c.Task
			} else {
				a := p.loads[j]
				label = fmt.Sprintf("%s · %d running · %d waiting", limitName(a.Name), a.Running, a.Waiting)
				detail = fmt.Sprintf("%s · %d min per call", simultaneous(a.Parallel), a.Minutes)
			}
			if i == j {
				rows = append(rows, selStyle.Render(fit("> "+label, w)))
			} else {
				rows = append(rows, titleStyle.Render("  "+label))
			}
			if per > 1 {
				rows = append(rows, mutedStyle.Render("    "+detail))
			}
			if per > 2 {
				rows = append(rows, "")
			}
		}
		if !p.showCalls && limit-len(rows) >= 3 {
			rows = append(rows, ruleStyle.Render(strings.Repeat("─", w)), mutedStyle.Render("Each limit covers all assigned roles."), mutedStyle.Render("Use /parallel for the whole project."))
		}
		return rows
	})
}

func (p *limitsScreen) editor(w, h int) string {
	title := []string{masthead("Limits · "+limitName(p.name), w, false, 0), mutedStyle.Render("All roles in this project")}
	footer := []string{mutedStyle.Render(shortcuts(w, "←→ choose", "Enter save", "Esc cancel", "↑↓ field", "r defaults"))}
	if p.message != "" {
		footer = append([]string{warnStyle.Render(p.message)}, footer...)
	}
	return panel(w, h, title, footer, func(limit int) []string {
		parallel := "At once        ‹ " + simultaneous(p.next.Parallel) + " ›"
		timeout := fmt.Sprintf("Time per call  ‹ %s ›", counted(p.next.TimeoutMinutes(), "minute"))
		values := []string{parallel, timeout}
		if w < 36 {
			values = []string{"At once · " + simultaneous(p.next.Parallel), fmt.Sprintf("Time · %d min", p.next.TimeoutMinutes())}
		}
		for i, line := range values {
			if i == p.field {
				values[i] = selStyle.Render(fit("> "+line, w))
			} else {
				values[i] = "  " + line
			}
		}
		if limit == 1 {
			return []string{values[p.field]}
		}
		hints := []string{"Extra calls wait in order. Waiting tasks keep their project slots.", "A lower limit lets current calls finish. A higher limit can start waiting calls."}
		if p.field == 1 {
			hints = []string{"The clock starts when the assistant begins. Waiting time doesn’t count.", "Calls stop at the time limit. Check Needs me if a task pauses."}
		}
		if limit >= 5 {
			values = append(values, "")
		}
		for _, hint := range hints {
			for _, part := range strings.Split(ansi.Wordwrap(hint, w, ""), "\n") {
				values = append(values, mutedStyle.Render(part))
			}
		}
		if limit >= len(values)+2 && w >= 48 {
			values = append(values, "", pendStyle.Render(fmt.Sprintf("Defaults · No extra limit · %d minutes per call", config.DefaultCallMinutes)))
		}
		return values
	})
}

func stepLabel(step string) string {
	if label := map[string]string{"work": "Editing", "plan": "Planning", "assignment": "Assigning work", "discussion": "Discussing a question", "review": "Reviewing", "repair": "Repairing", "revision": "Revising", "conflict": "Resolving a conflict"}[step]; label != "" {
		return label
	}
	return oneLine(outputText(step))
}

func callTime(c store.AssistantCall, now time.Time) string {
	value, label := c.StartedAt, "Running"
	if c.Waiting() {
		value, label = c.QueuedAt, "Waiting"
	}
	start, err := time.Parse(store.TimeLayout, value)
	if err != nil {
		return label
	}
	elapsed := max(0, now.Sub(start).Truncate(time.Second))
	if c.Waiting() {
		return fmt.Sprintf("%s %s", label, elapsed)
	}
	if elapsed > time.Duration(c.Minutes)*time.Minute+30*time.Second {
		return "Over time · Check worker"
	}
	return fmt.Sprintf("%s %s of %dm", label, elapsed, c.Minutes)
}
