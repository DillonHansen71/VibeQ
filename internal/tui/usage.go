package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
)

type modelTotal struct {
	name  string
	count int64
}

func projectUsage(tasks []store.Task) ([]modelTotal, int64) {
	byModel := map[string]int64{}
	var sum int64
	for _, task := range tasks {
		for model, n := range task.ModelTokens {
			byModel[model] += n
			sum += n
		}
	}
	var rows []modelTotal
	for model, n := range byModel {
		rows = append(rows, modelTotal{model, n})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].count == rows[j].count {
			return rows[i].name < rows[j].name
		}
		return rows[i].count > rows[j].count
	})
	return rows, sum
}
func digits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
func (r modelTotal) label() string { return oneLine(outputText(r.name)) + " " + digits(r.count) }
func (m Model) tokenLine(width int) string {
	models, total := projectUsage(m.snap.Tasks)
	if len(models) == 0 {
		return trunc("Project tokens · none reported", width)
	}
	line := "Project tokens · " + digits(total)
	for i, r := range models {
		next := line + " · " + r.label()
		suffix := ""
		if i+1 < len(models) {
			suffix = " · /tokens"
		}
		if ansi.StringWidth(next+suffix) > width {
			return trunc(line+" · /tokens", width)
		}
		line = next
	}
	return line
}
func (m Model) tokenView() string {
	rows, total := projectUsage(m.snap.Tasks)
	lines := []string{titleStyle.Render(trunc("Project tokens · "+digits(total), m.width))}
	if len(rows) == 0 {
		lines = append(lines, "No usage reported yet.")
	}
	limit := max(1, m.height-2)
	offset := min(m.tokenOffset, max(0, len(rows)-limit))
	for _, r := range rows[offset:min(len(rows), offset+limit)] {
		lines = append(lines, trunc(fmt.Sprintf("%s  %s", digits(r.count), oneLine(outputText(r.name))), m.width))
	}
	return strings.Join(append(lines, trunc("↑↓ scroll · Esc back", m.width)), "\n")
}
