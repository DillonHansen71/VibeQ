package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// The picker owns a stable list of IDs while the board refreshes. Space
// cannot select a different request just because one finished above it.
type orderPicker struct {
	task       store.Parent
	options    []orderOption
	cursor     int
	message    string
	batchCard  int
	wholeBatch int
}

type orderOption struct {
	id, name, progress string
	checked            bool
	rank               int
}

func (m *Model) pickOrder(existing bool) {
	target := store.Parent{TargetBranch: m.branch, Delivery: m.delivery, Prompt: m.prompt.Value()}
	if strings.HasPrefix(strings.TrimSpace(target.Prompt), "/") {
		target.Prompt = ""
	}
	selected := m.after
	var all []string
	card := 0
	if existing {
		task := m.selected()
		if task == nil {
			return
		}
		if (task.Status != "queued" && task.Status != "backlog" && task.Status != "paused") || task.Routed || task.NeedsInput {
			m.flash = "Choose a saved request or one that hasn’t started"
			return
		}
		target = task.Parent
		selected = nil
		for _, p := range task.Prerequisites {
			selected = append(selected, p.ID)
		}
	} else if e := m.intake; e != nil {
		item := e.cards[e.cursor].item
		card, selected, all = e.cursor+1, item.AfterTasks, e.settings.After
		target = store.Parent{Prompt: item.Description, TargetBranch: e.review.Branch, Delivery: e.settings.Delivery, Project: e.review.Project}
	} else if target.Hosted() {
		origin, err := gitx.GitHubOrigin(m.repo)
		if err != nil {
			m.flash = err.Error()
			return
		}
		target.Project = origin.Project
	}
	p := &orderPicker{task: target, batchCard: card, wholeBatch: len(all)}
	open := map[string]string{}
	for i := len(m.snap.Tasks) - 1; i >= 0; i-- {
		task := m.snap.Tasks[i]
		on := slices.Contains(selected, task.ID)
		if task.ID == target.ID || task.Status == "cancelled" && !on || slices.Contains(all, task.ID) {
			continue
		}
		matches := task.TargetBranch == target.TargetBranch && target.Hosted() == task.Hosted() && strings.EqualFold(task.Project, target.Project)
		if !on && (task.Status == "complete" || !matches) {
			continue
		}
		label := task.Progress()
		if task.Status == "backlog" {
			label = "Saved · Start this one first"
		}
		if task.Requester != "" {
			label += " · " + task.Requester
		}
		if on && !matches {
			label = "Different destination · Deselect or switch back"
		} else if task.Status != "complete" && task.Status != "cancelled" && target.Prompt != "" {
			open[task.ID] = task.Prompt
		}
		p.options = append(p.options, orderOption{id: task.ID, name: taskName(task.Prompt), progress: oneLine(outputText(label)), checked: on})
	}
	hints := engine.SimilarRequests(target.Prompt, open)
	ranks := map[string]int{}
	for i, id := range hints {
		ranks[id] = len(hints) - i
	}
	for i := range p.options {
		o := &p.options[i]
		if o.rank = ranks[o.id]; o.rank > 0 {
			o.progress = "Similar wording · " + o.progress
		}
	}
	slices.SortStableFunc(p.options, func(a, b orderOption) int {
		if a.checked == b.checked {
			return cmp.Compare(b.rank, a.rank)
		}
		if a.checked {
			return -1
		}
		return 1
	})
	m.orderPicker = p
	m.flash = ""
}

func (p orderPicker) ids() []string {
	var ids []string
	for _, o := range p.options {
		if o.checked {
			ids = append(ids, o.id)
		}
	}
	return ids
}

func (m Model) orderKey(key string) (tea.Model, tea.Cmd) {
	p := m.orderPicker
	n := len(p.options)
	move := func(delta int) { p.cursor = max(0, min(n-1, p.cursor+delta)) }
	switch key {
	case "esc", "q":
		m.orderPicker = nil
	case "down", "j":
		move(1)
	case "up", "k":
		move(-1)
	case "pgup":
		move(-max(1, m.height/2-4))
	case "pgdown":
		move(max(1, m.height/2-4))
	case "home":
		move(-n)
	case "end":
		move(n)
	case " ", "space":
		if n > 0 {
			p.options[p.cursor].checked = !p.options[p.cursor].checked
			p.message = ""
		}
	case "c":
		for i := range p.options {
			p.options[i].checked = false
		}
		p.message = ""
	case "enter":
		ids := p.ids()
		if p.batchCard > 0 {
			e := m.intake
			old := slices.Clone(e.cards)
			e.cards[e.cursor].item.AfterTasks = ids
			if !e.preview(m.repo, false) {
				e.cards = old
				p.message = e.message
				return m, nil
			}
			e.remember(old)
			e.message = fmt.Sprintf("Card %d · Wait for %d additional requests · u undo", p.batchCard, len(ids))
			if len(ids) == 0 {
				e.message = fmt.Sprintf("Card %d · No extra wait · u undo", p.batchCard)
			}
		} else if p.task.ID == "" {
			m.after = ids
			m.flash = "Next request · Can start independently"
			if len(ids) > 0 {
				m.flash = fmt.Sprintf("Next request · Wait for %d to merge", len(ids))
			}
		} else {
			st, err := store.Open(m.repo)
			if err == nil {
				err = st.SetPrerequisites(p.task, ids)
				st.Close()
			}
			if err != nil {
				p.message = err.Error()
				return m, nil
			}
			m.flash = "Order saved · " + taskName(p.task.Prompt)
		}
		m.orderPicker = nil
		m.reload()
	default:
		return m, nil
	}
	if m.orderPicker == nil && m.focus == focusPrompt && !m.detail && m.intake == nil {
		return m, textinput.Blink
	}
	return m, nil
}

func (p orderPicker) view(width, height int) string {
	w, h := max(1, width), max(1, height)
	name := "Next request"
	if p.task.Prompt != "" {
		name = taskName(p.task.Prompt)
	}
	if p.batchCard > 0 {
		name = fmt.Sprintf("Card %d · %s", p.batchCard, name)
	}
	where := "Local · " + p.task.TargetBranch
	if p.task.Hosted() {
		where = "GitHub · " + p.task.TargetBranch
	}
	lines := []string{titleStyle.Render(trunc("Start after · "+name, w))}
	add := func(style func(...string) string, text string) { lines = append(lines, style(trunc(text, w))) }
	if h >= 7 {
		add(mutedStyle.Render, where+" · Wait for the selected changes to merge")
	}
	if h >= 9 {
		lines = append(lines, ruleStyle.Render(strings.Repeat("─", w)))
	}
	feedback := "No selection · Can start independently"
	if n := len(p.ids()); n > 0 {
		feedback = fmt.Sprintf("%d selected · All must merge before work starts", n)
	}
	if p.task.Status == "backlog" {
		feedback += " · Stays saved until started"
	}
	if p.wholeBatch > 0 {
		feedback = fmt.Sprintf("%d selected here · %d already apply to every card", len(p.ids()), p.wholeBatch)
	}
	if p.message != "" {
		feedback = p.message
	}
	hint := "Space select · Enter save · c clear · ↑↓ move · Esc cancel"
	if w < 45 {
		hint = "Space pick · Enter save · Esc"
	}
	footer := []string{warnStyle.Render(trunc(feedback, w)), mutedStyle.Render(shortcutHint(hint, w))}
	if h < 5 {
		footer = footer[1:]
	}
	limit := max(0, h-len(lines)-len(footer))
	if len(p.options) == 0 {
		for _, msg := range []string{"No matching requests yet.", "Save a request for this branch first.", "Return here and select it to set the order."} {
			if limit <= 0 {
				break
			}
			add(mutedStyle.Render, msg)
			limit--
		}
	} else {
		rows := 1
		if limit >= 4 {
			rows = 2
		}
		shown := limit / rows
		start := min(max(0, p.cursor-shown+1), max(0, len(p.options)-shown))
		for i := start; i < min(len(p.options), start+shown); i++ {
			o := p.options[i]
			mark := "[ ] "
			if o.checked {
				mark = "[✓] "
			}
			label := mark + o.name
			if p.cursor == i {
				lines = append(lines, selStyle.Render(fit("> "+label, w)))
			} else {
				add(titleStyle.Render, "  "+label)
			}
			if rows == 2 {
				add(mutedStyle.Render, "      "+o.progress+" · "+o.id)
			}
		}
	}
	for len(lines) < h-len(footer) {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return strings.Join(lines[:min(h, len(lines))], "\n")
}
