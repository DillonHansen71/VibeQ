package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
)

type lane struct {
	title string
	start int
	cards []*store.Task
}

func (m *Model) setBoard(on bool) {
	m.guide, m.flash, m.focus = nil, "", focusList
	m.prompt.Blur()
	m.board = nil
	if on {
		m.board = []lane{{title: "Backlog"}, {title: "Ready"}, {title: "Working"}, {title: "Review"}, {title: "Done"}}
	}
	m.reload()
}

// A single ordering drives keyboard movement, rendering and selection.
// Resize only changes how we lay out those same tasks.
func (m *Model) boardOrder(tasks []*store.Task) {
	columns := make(map[string]*lane, len(m.board))
	for i := range m.board {
		l := &m.board[i]
		l.cards = nil
		columns[l.title] = l
	}
	for _, t := range tasks {
		l := columns[t.Stage()]
		l.cards = append(l.cards, t)
	}
	for i := range m.board {
		l := &m.board[i]
		l.start = len(m.order)
		slices.SortStableFunc(l.cards, func(a, b *store.Task) int {
			if l.title == "Ready" {
				waitingA, waitingB := len(a.WaitingOn()) > 0, len(b.WaitingOn()) > 0
				if waitingA != waitingB {
					if waitingA {
						return 1
					}
					return -1
				}
			}
			if l.title == "Ready" || l.title == "Backlog" {
				return store.CompareQueue(a.Parent, b.Parent)
			}
			if l.title == "Done" {
				return strings.Compare(b.UpdatedAt, a.UpdatedAt)
			}
			return strings.Compare(a.CreatedAt, b.CreatedAt)
		})
		if len(l.cards) > 0 {
			label := fmt.Sprintf("%s · %d", l.title, len(l.cards))
			if n := l.waiting(); n > 0 {
				if n == len(l.cards) {
					label = fmt.Sprintf("Waiting · %d", n)
				} else {
					label = fmt.Sprintf("Ready · %d · %d waiting", len(l.cards)-n, n)
				}
			}
			m.layout.lines = append(m.layout.lines, browseLine{heading: label})
		}
		for _, t := range l.cards {
			m.addCard(t)
		}
	}
}

func (m Model) boardPosition() (int, int) {
	for i, l := range m.board {
		if m.cursor >= l.start && m.cursor < l.start+len(l.cards) {
			return i, m.cursor - l.start
		}
	}
	return -1, -1
}

func (m *Model) moveLane(dir int) {
	col, row := m.boardPosition()
	if col < 0 {
		return
	}
	for i := col + dir; i >= 0 && i < len(m.board); i += dir {
		l := m.board[i]
		if len(l.cards) > 0 {
			m.cursor = l.start + min(row, len(l.cards)-1)
			return
		}
	}
}

func queueProgress(t *store.Task) string {
	progress := t.Progress()
	if !t.Manageable() {
		return progress
	}
	switch t.Priority {
	case "high":
		return "High · " + progress
	case "low":
		return "Low · " + progress
	}
	return progress
}

func boardAssignee(t *store.Task) string {
	people := t.Assignees()
	for i, name := range people {
		people[i] = assistantName(name)
		if name == "claude" {
			people[i] = "Claude"
		}
	}
	label := strings.Join(people, " + ")
	if t.Requester != "" {
		label = t.Requester + " → " + label
	}
	return oneLine(outputText(label))
}

func (m Model) boardView(width, limit int) string {
	if len(m.order) == 0 {
		return m.emptyProject(width, limit)
	}
	if width < 100 || limit < 4 {
		return m.visibleCards(width, limit)
	}
	col, row := m.boardPosition()
	cardWidth := (width - (len(m.board)-1)*3) / len(m.board)
	// When there's room, wrap the title onto a second line. At least
	// one entire card and its state must fit in the selected column.
	rows := 4
	if limit >= 7 {
		rows = 6
	}
	if limit >= 11 && limit <= 12 {
		rows = 5
	}
	headerRows := 1
	if limit >= rows+1 {
		headerRows = 2
	}
	count := max(1, (limit-headerRows+1)/rows)
	columns := make([][]string, len(m.board))
	height := 1
	for i, l := range m.board {
		n := len(l.cards)
		label := fmt.Sprintf("%s %d", l.title, n)
		start := 0
		style := mutedStyle
		divider := "─"
		if n > 0 {
			style = pendStyle
		}
		if i == col {
			style = titleStyle
			divider = "━"
			if n > count {
				label = fmt.Sprintf("%s %d/%d", l.title, row+1, n)
				start = max(0, min(row-count/2, n-count))
			}
		}
		if waiting := l.waiting(); waiting > 0 {
			if waiting == n {
				label = strings.Replace(label, "Ready", "Waiting", 1)
			} else if ansi.StringWidth(label)+6 < cardWidth {
				label += fmt.Sprintf(" · %d wait", waiting)
			}
		}
		lines := []string{style.Render(fit(label, cardWidth))}
		if headerRows == 2 {
			lines = append(lines, style.Render(strings.Repeat(divider, cardWidth)))
		}
		for j := start; j < min(n, start+count); j++ {
			t := l.cards[j]
			lines = append(lines, columnCard(t, cardWidth, rows, i == col && j == row)...)
		}
		columns[i] = lines
		height = max(height, len(lines)-1)
	}
	lines := make([]string, min(height, limit))
	for y := range lines {
		cells := make([]string, len(columns))
		for i, lines := range columns {
			if y < len(lines) && lines[y] != "" {
				cells[i] = lines[y]
			} else {
				cells[i] = strings.Repeat(" ", cardWidth)
			}
		}
		lines[y] = strings.Join(cells, ruleStyle.Render(" │ "))
	}
	return strings.Join(lines, "\n")
}

func (l lane) waiting() int {
	if l.title != "Ready" {
		return 0
	}
	n := 0
	for _, task := range l.cards {
		if len(task.WaitingOn()) > 0 {
			n++
		}
	}
	return n
}

func priorityLabel(t *store.Task) string {
	if t.Manageable() {
		switch t.Priority {
		case "high":
			return "High"
		case "low":
			return "Low"
		}
	}
	return ""
}

func boardStep(t *store.Task, space int) string {
	text := oneLine(outputText(t.Progress()))
	if ansi.StringWidth(text) <= space {
		return text
	}
	if t.Status == "backlog" {
		return "Saved"
	}
	if t.Status == "queued" {
		if n := len(t.WaitingOn()); n > 0 {
			if space < 11 {
				return fmt.Sprintf("Wait %d", n)
			}
			return fmt.Sprintf("Waits for %d", n)
		}
	}
	if t.Status == "complete" && !t.Hosted() {
		return "Merged"
	}
	if t.AwaitingMerge() {
		return "Approve"
	}
	return text
}

func columnCard(t *store.Task, width, rows int, active bool) []string {
	var lines []string
	name := taskName(t.Prompt)
	key := groupKey(t.Parent)
	mark := taskMark(key) + " "
	if active {
		mark = "> "
	}
	titles := []string{name}
	if rows == 6 && ansi.StringWidth(name) > width-2 {
		titles = strings.SplitN(ansi.Wordwrap(name, width-2, ""), "\n", 2)
	}
	first := fit(mark+titles[0], width)
	if active {
		first = selStyle.Render(first)
	}
	lines = append(lines, first)
	if rows == 6 {
		next := ""
		if len(titles) > 1 {
			next = "  " + strings.Join(strings.Fields(titles[1]), " ")
		}
		next = fit(next, width)
		if active && len(titles) > 1 {
			next = selStyle.Render(next)
		}
		lines = append(lines, next)
	}
	by := boardAssignee(t)
	branch := oneLine(outputText(t.TargetBranch))
	if t.Hosted() {
		branch = "GitHub · " + branch
	}
	if p := priorityLabel(t); p != "" {
		branch = p + " · " + branch
	}
	if rows == 4 && t.Requester == "" {
		by = branch + " · " + by
	}
	lines = append(lines, mutedStyle.Render(fit("  "+by, width)))
	if rows >= 5 {
		lines = append(lines, mutedStyle.Render(fit("  "+branch, width)))
	}
	step := boardStep(t, width-2)
	lines = append(lines, colorStatus(key).Render(fit("  "+step, width)), "")
	return lines
}

type compactWidths struct {
	name, by, branch, step int
}

func boardWidths(w int) compactWidths {
	c := compactWidths{name: w}
	if w >= 30 {
		// Leave space for “High · Saved for later” at 80 columns.
		c.step = min(22, max(13, w/4, (w-36)/2))
		c.name -= c.step + 1
	}
	if w >= 55 {
		c.branch = min(11, max(6, w/11))
		c.name -= c.branch + 1
	}
	if w >= 67 {
		c.by = min(23, w/4)
		c.name -= c.by + 1
	}
	return c
}

func (m Model) compactCard(t *store.Task, w int, active bool) string {
	c := boardWidths(w)
	key := groupKey(t.Parent)
	mark := taskMark(key)
	prefix := "  "
	if active {
		prefix = "> "
	}
	var step string
	if c.step > 0 {
		if p := priorityLabel(t); p != "" {
			step = p + " · "
		}
		step += boardStep(t, c.step-ansi.StringWidth(step))
		// With just a title and status, align the status to the right
		// and give the title any space left by short labels like Saved.
		if c.branch == 0 {
			c.step = min(c.step, ansi.StringWidth(step))
			c.name = w - c.step - 1
		}
	}
	line := fit(prefix+mark+" "+taskName(t.Prompt), c.name)
	if c.by > 0 {
		line += " " + fit(boardAssignee(t), c.by)
	}
	if c.branch > 0 {
		line += " " + fit(oneLine(outputText(t.TargetBranch)), c.branch)
	}
	if c.step > 0 {
		step = fit(step, c.step)
		if !active {
			step = colorStatus(key).Render(step)
		}
		line += " " + step
	}
	if active {
		line = selStyle.Render(fit(line, w))
	}
	return line
}

func selectedContext(t *store.Task, w int) string {
	by := boardAssignee(t)
	branch := oneLine(outputText(t.TargetBranch))
	title := taskName(t.Prompt)
	if t.Status == "queued" && len(t.WaitingOn()) > 0 && w < 55 {
		return trunc(oneLine(outputText(t.Progress())), w)
	}
	if w >= 55 {
		if p := priorityLabel(t); p != "" {
			by = p + " · " + by
		}
		if t.Status == "queued" && len(t.WaitingOn()) > 0 {
			return trunc(by+" · "+oneLine(outputText(t.Progress())), w)
		}
		return trunc(by+" · "+branch+" · "+title, w)
	}
	return trunc(title+" · "+by, w)
}
