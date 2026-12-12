package tui

import (
	"cmp"
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

type limitsScreen struct {
	programs           []string
	name, task         string
	showCalls, editing bool
	field              int
	before, next       config.AssistantLimit
	message            string
	loads              []engine.AssistantLoad
	calls              []store.AssistantCall
	titles             map[string]string
}

func (m *Model) openLimits() {
	cfg, err := config.Load(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.limits = &limitsScreen{programs: engine.ProjectAssistants(cfg)}
	m.flash = ""
	m.reload()
	if m.flash != "" {
		m.limits.message = oneLine(outputText(m.flash))
	}
}

func (p *limitsScreen) update(snap store.Snapshot, q config.QueueSettings) {
	p.titles = map[string]string{}
	p.calls = nil
	for i := range snap.Tasks {
		t := &snap.Tasks[i]
		if t.Call != nil {
			p.titles[t.ID] = taskName(t.Prompt)
			p.calls = append(p.calls, *t.Call)
			if !slices.Contains(p.programs, t.Call.Name) {
				p.programs = append(p.programs, t.Call.Name)
			}
		}
	}
	slices.SortFunc(p.calls, func(a, b store.AssistantCall) int {
		return cmp.Or(cmp.Compare(a.QueuedAt, b.QueuedAt), cmp.Compare(a.Task, b.Task))
	})
	p.loadSettings(q)
}

func (p *limitsScreen) loadSettings(q config.QueueSettings) {
	p.loads = engine.AssistantLoads(p.programs, q.AssistantLimits, p.calls)
	if p.editing {
		return
	}
	if p.index(false) < 0 && len(p.loads) > 0 {
		p.name = p.loads[0].Name
	}
	if p.index(true) < 0 && len(p.calls) > 0 {
		p.task = p.calls[0].Task
		for _, call := range p.calls {
			if call.Name == p.name {
				p.task = call.Task
				break
			}
		}
	}
}

func (p *limitsScreen) index(calls bool) int {
	if calls {
		return slices.IndexFunc(p.calls, func(c store.AssistantCall) bool { return c.Task == p.task })
	}
	return slices.IndexFunc(p.loads, func(a engine.AssistantLoad) bool { return a.Name == p.name })
}

func (p *limitsScreen) change(amount int) {
	values := []int{0, 1, 2, 3, 4, 6, 8, 12, 16, 24, 32}
	option := &p.next.Parallel
	if p.field == 1 {
		values = []int{1, 2, 5, 10, 15, 20, 30, 45, 60, 90, 120}
		option = &p.next.Minutes
	}
	current := *option
	if p.field == 1 && current == 0 {
		current = config.DefaultCallMinutes
	}
	i, found := slices.BinarySearch(values, current)
	if !found {
		if amount < 0 {
			i--
		}
	} else {
		i += amount
	}
	*option = values[max(0, min(i, len(values)-1))]
	if p.field == 1 && *option == config.DefaultCallMinutes {
		*option = 0
	}
}

func (m Model) limitsKey(key string) (tea.Model, tea.Cmd) {
	p := m.limits
	p.message = ""
	if p.editing {
		switch key {
		case "esc", "q":
			p.editing = false
		case "up", "down", "k", "j", "tab", "shift+tab":
			p.field = 1 - p.field
		case "left", "h", "-":
			p.change(-1)
		case "right", "l", "+", " ":
			p.change(1)
		case "r":
			p.next = config.AssistantLimit{}
		case "enter":
			if err := config.SaveAssistantLimit(m.repo, p.name, p.before, p.next); err != nil {
				p.message = oneLine(outputText(err.Error()))
				break
			}
			p.editing = false
			m.reload()
			p.message = "Saved for new calls · Running calls keep their time limit"
		}
		return m, nil
	}
	n := len(p.loads)
	if p.showCalls {
		n = len(p.calls)
	}
	i := p.index(p.showCalls)
	move := func(index int) {
		if n == 0 {
			return
		}
		index = max(0, min(index, n-1))
		if p.showCalls {
			p.task = p.calls[index].Task
		} else {
			p.name = p.loads[index].Name
		}
	}
	switch key {
	case "up", "k":
		move(i - 1)
	case "down", "j":
		move(i + 1)
	case "home":
		move(0)
	case "end":
		move(n - 1)
	case "pgup":
		move(i - max(1, m.height/2-4))
	case "pgdown":
		move(i + max(1, m.height/2-4))
	case "esc", "q":
		m.limits = nil
	case "g":
		m.openLimits()
		if m.limits != nil {
			m.limits.showCalls = p.showCalls
			if m.flash != "" {
				m.limits.message = oneLine(outputText(m.flash))
			}
		}
	case "tab", "shift+tab":
		p.showCalls = !p.showCalls
		if p.showCalls {
			for _, call := range p.calls {
				if call.Name == p.name {
					p.task = call.Task
					break
				}
			}
		} else if i >= 0 {
			p.name = p.calls[i].Name
		}
	case "enter":
		if i < 0 {
			break
		}
		if p.showCalls {
			// Anchor the open task independently of this live list. Other
			// calls can start and finish while a person reads the detail.
			m.detail, m.detailBaseID = true, p.task
			m.openDetail()
			break
		}
		p.editing, p.field = true, 0
		p.before = m.queue.AssistantLimits[p.name]
		p.next = p.before
	}
	return m, nil
}

func limitName(name string) string {
	if name == "custom" {
		return "Custom commands"
	}
	return oneLine(outputText(assistantName(name)))
}

func simultaneous(n int) string {
	if n == 0 {
		return "No extra limit"
	}
	if n == 1 {
		return "One at a time"
	}
	return fmt.Sprintf("Up to %d at once", n)
}
