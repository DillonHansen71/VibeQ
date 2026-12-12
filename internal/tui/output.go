package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/tasklog"
)

var outputWhitespace = strings.NewReplacer("\r", "\n", "\t", "    ")

// Subprocess output is text, never terminal instructions. This also shows
// partial lines and converts carriage-return progress updates into new lines.
func outputText(raw string) string {
	s := ansi.Strip(strings.ToValidUTF8(raw, "�"))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = outputWhitespace.Replace(s)
	return strings.Trim(strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return -1
		}
		return r
	}, s), "\n")
}

func (m *Model) refreshOutput() {
	task := m.selected()
	if !m.detail || task == nil {
		return
	}
	if task.ID != m.outputID {
		m.outputID = task.ID
		m.outputBack = 0
		m.outputFrozen = false
	}
	if m.outputFrozen {
		return
	}
	raw, err := tasklog.Tail(m.repo, task.ID)
	if err != nil {
		m.output = "Could not read task output: " + err.Error()
		return
	}
	m.output = outputText(raw)
}

func (m Model) outputLines(width int) []string {
	if m.output == "" {
		if task := m.selected(); task != nil && (task.Status == "running" || task.Status == "queued") && !task.NeedsInput {
			return []string{"Waiting for command output…"}
		}
		return []string{"No output recorded for this task."}
	}
	return strings.Split(ansi.Hardwrap(m.output, max(1, width), true), "\n")
}

func (m Model) outputView(width, limit int) string {
	task := m.selected()
	if task == nil {
		return ""
	}
	title := "Task output"
	if m.outputFrozen {
		title += " · paused"
	}
	heading := titleStyle.Render(trunc(title+" · "+taskName(task.Prompt), width))
	if limit <= 1 {
		return heading
	}
	lines := m.outputLines(width)
	n := limit - 1
	end := len(lines) - min(m.outputBack, max(0, len(lines)-n))
	return heading + "\n" + strings.Join(lines[max(0, end-n):end], "\n")
}
