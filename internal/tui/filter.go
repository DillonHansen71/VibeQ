package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/store"
)

const (
	byState = iota
	byRequester
	byAssistant
	byBranch
	byBatch
	filterCount
)
const unnamedRequester = "\x00"

var filterNames = [filterCount]string{"Show", "Requester", "Assistant", "Branch", "Batch"}
var filterStates = []string{"Open", "Needs me", "High priority", "Ready now", "Waiting", "Paused", "Pull requests", "Backlog", "Ready", "Working", "Review", "Done"}

type cardFilter struct {
	query  string
	values [filterCount]string
}

type cardFacts struct {
	task   *store.Task
	values [filterCount][]string
	text   string
}

func (m Model) facts() []cardFacts {
	decisions := make(map[string]bool, len(m.inbox.items))
	for _, d := range m.inbox.items {
		decisions[d.ParentID] = true
	}
	out := make([]cardFacts, 0, len(m.snap.Tasks))
	for i := range m.snap.Tasks {
		t := &m.snap.Tasks[i]
		if t.Status == "cancelled" {
			continue
		}
		f := cardFacts{task: t}
		stage := t.Stage()
		tags := []string{stage}
		if stage != "Done" {
			tags = append(tags, "Open")
		}
		if decisions[t.ID] {
			tags = append(tags, "Needs me")
		}
		if t.Priority == "high" && stage != "Done" {
			tags = append(tags, "High priority")
		}
		if t.Status == "queued" && len(t.WaitingOn()) == 0 {
			tags = append(tags, "Ready now")
		}
		if t.Status == "paused" {
			tags = append(tags, "Paused")
		}
		if t.WaitingForAssistant || len(t.WaitingOn()) != 0 || slices.ContainsFunc(t.Subtasks, func(sub store.Subtask) bool { return sub.Held }) {
			tags = append(tags, "Waiting")
		}
		if t.Hosted() || len(t.Reviews) > 0 || len(t.Publications) > 0 {
			tags = append(tags, "Pull requests")
		}
		f.values[byState] = tags
		requester := t.Requester
		if requester == "" {
			requester = unnamedRequester
		}
		f.values[byRequester] = []string{requester}
		f.values[byAssistant] = t.Assignees()
		f.values[byBranch] = []string{t.TargetBranch}
		if t.Batch != nil {
			f.values[byBatch] = []string{t.Batch.ID}
		}
		parts := []string{t.Prompt, t.Status, t.Progress(), t.Profile, t.Priority, t.Requester}
		for field, set := range f.values {
			if field != byBatch {
				parts = append(parts, set...)
			}
		}
		for _, sub := range t.Subtasks {
			parts = append(parts, sub.Profile, sub.Deliverable)
		}
		for _, pr := range t.Reviews {
			parts = append(parts, pr.URL)
		}
		for _, pub := range t.Publications {
			parts = append(parts, pub.URL)
		}
		// A quoted phrase must come from a single field on the card.
		f.text = strings.ToLower(strings.Join(parts, "\n"))
		out = append(out, f)
	}
	return out
}

func (f cardFilter) terms() []string {
	var terms []string
	for i, part := range strings.Split(strings.ToLower(f.query), `"`) {
		if i%2 == 0 {
			terms = append(terms, strings.Fields(part)...)
		} else if phrase := strings.TrimSpace(part); phrase != "" {
			terms = append(terms, phrase)
		}
	}
	return terms
}

// Keep short searches like "9" from matching random digits in hidden IDs.
func matchesCardID(id, term string) bool {
	return id == term || len(term) >= 4 && strings.HasPrefix(id, term)
}

func (f cardFilter) match(item cardFacts, terms []string, except int) bool {
	for i, v := range f.values {
		if i != except && v != "" && !slices.Contains(item.values[i], v) {
			return false
		}
	}
	for _, term := range terms {
		if !strings.Contains(item.text, term) && !matchesCardID(item.task.ID, term) &&
			(item.task.Batch == nil || !matchesCardID(item.task.Batch.ID, term)) {
			return false
		}
	}
	return true
}

func (f cardFilter) active() bool { return f != (cardFilter{}) }

func (m Model) filteredTasks() []*store.Task {
	tasks := make([]*store.Task, 0, len(m.snap.Tasks))
	if !m.filter.active() {
		for i := range m.snap.Tasks {
			if t := &m.snap.Tasks[i]; t.Status != "cancelled" {
				tasks = append(tasks, t)
			}
		}
		return tasks
	}
	terms := m.filter.terms()
	for _, item := range m.facts() {
		if m.filter.match(item, terms, -1) {
			tasks = append(tasks, item.task)
		}
	}
	return tasks
}

func filterName(field int, value string) string {
	if value == "" {
		return []string{"All cards", "All requesters", "All assistants", "All branches", "All batches"}[field]
	}
	switch field {
	case byRequester:
		if value == unnamedRequester {
			return "No requester name"
		}
	case byAssistant:
		value = assistantName(value)
	}
	return oneLine(outputText(value))
}

func (f cardFilter) label() string {
	var parts []string
	if f.query != "" {
		query := oneLine(outputText(f.query))
		if !strings.Contains(query, `"`) {
			query = "“" + query + "”"
		}
		parts = append(parts, query)
	}
	for i, v := range f.values {
		if v != "" {
			parts = append(parts, filterName(i, v))
		}
	}
	if len(parts) == 0 {
		return "All cards"
	}
	return strings.Join(parts, " · ")
}

type filterPicker struct {
	draft   cardFilter
	field   int
	query   textinput.Model
	facts   []cardFacts
	options [filterCount][]string
	batches map[string]string
}

func (m *Model) openFilter(query string) tea.Cmd {
	m.reload()
	p := &filterPicker{draft: m.filter, query: textinput.New(), facts: m.facts(), batches: map[string]string{}}
	if query != "" {
		p.draft.query = query
	}
	p.query.Prompt = "Find  "
	p.query.Placeholder = `Request, person, branch, PR or "exact phrase"`
	p.query.CharLimit = 120
	p.query.Width = max(1, m.width-7)
	p.query.SetValue(p.draft.query)
	p.query.CursorEnd()
	// Keep choices stable while the worker updates the underlying board.
	// Apply evaluates the filter against the latest project snapshot.
	var choices [filterCount]map[string]bool
	for i := range filterCount {
		choices[i] = map[string]bool{"": true, p.draft.values[i]: true}
	}
	for _, item := range p.facts {
		for i, set := range item.values {
			for _, v := range set {
				choices[i][v] = true
			}
		}
		if b := item.task.Batch; b != nil && (b.Position == 1 || p.batches[b.ID] == "") {
			p.batches[b.ID] = taskName(item.task.Prompt)
		}
	}
	p.options[byState] = append([]string{""}, filterStates...)
	for i := 1; i < filterCount; i++ {
		for v := range choices[i] {
			p.options[i] = append(p.options[i], v)
		}
		slices.Sort(p.options[i])
	}
	m.picker = p
	m.flash = ""
	m.prompt.Blur()
	return p.query.Focus()
}

func (p *filterPicker) move(key string) {
	options := p.options[p.field]
	current := slices.Index(options, p.draft.values[p.field])
	p.draft.values[p.field] = options[moveChoice(current, len(options), key)]
}

func (m Model) filterInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := m.picker
	if key, ok := msg.(tea.KeyMsg); ok {
		switch k := key.String(); k {
		case "esc":
			m.picker = nil
			if m.focus == focusPrompt {
				cmd := m.prompt.Focus()
				return m, cmd
			}
			return m, nil
		case "enter":
			m.filter = p.draft
			m.picker = nil
			m.focus = focusList
			m.reload()
			return m, nil
		case "ctrl+r":
			p.query.SetValue("")
			p.draft = cardFilter{}
			p.field = byState
			return m, nil
		case "tab", "shift+tab":
			step := 1
			if k == "shift+tab" {
				step = -1
			}
			p.field = (p.field + step + filterCount) % filterCount
			return m, nil
		case "up", "down", "pgup", "pgdown", "home", "end":
			p.move(k)
			return m, nil
		}
	}
	var cmd tea.Cmd
	p.query, cmd = p.query.Update(msg)
	p.draft.query = strings.TrimSpace(p.query.Value())
	return m, cmd
}

func (p *filterPicker) view(w, h int) string {
	w = max(w, 1)
	terms := p.draft.terms()
	counts := map[string]int{}
	for _, t := range p.facts {
		if !p.draft.match(t, terms, p.field) {
			continue
		}
		counts[""]++
		for _, v := range t.values[p.field] {
			if v != "" {
				counts[v]++
			}
		}
	}
	current := p.draft.values[p.field]
	n := counts[current]
	title := fmt.Sprintf("Filter cards · %d of %d", n, len(p.facts))
	tabs := filterNames
	tabs[p.field] = "[" + tabs[p.field] + "]"
	names := strings.Join(tabs[:], "  ")
	if w < 55 {
		names = fmt.Sprintf("%d/%d · %s · Tab next", p.field+1, filterCount, filterNames[p.field])
	}
	top := []string{masthead(title, w, false, 0), p.query.View(), pendStyle.Render(names), ruleStyle.Render(strings.Repeat("─", w))}
	hint := "↑↓ choose · Tab next · Enter apply · Ctrl+R reset · Esc cancel"
	if w < 62 {
		hint = "Tab next · Enter apply · Esc back"
	}
	if w < 35 {
		hint = "Enter apply · Esc back"
	}
	bottom := []string{ruleStyle.Render(strings.Repeat("─", w)), titleStyle.Render(p.draft.label()), mutedStyle.Render(hint)}
	return panel(w, h, top, bottom, func(limit int) []string {
		opts := p.options[p.field]
		cursor := slices.Index(opts, current)
		start := max(0, min(cursor-limit/2, len(opts)-limit))
		var lines []string
		for i := start; i < min(start+limit, len(opts)); i++ {
			value := opts[i]
			label := filterName(p.field, value)
			if p.field == byBatch && p.batches[value] != "" {
				label += " · " + p.batches[value]
			}
			count := fmt.Sprint(counts[value])
			row := fit(label, max(1, w-len(count)-4)) + " " + count
			switch {
			case i == cursor:
				lines = append(lines, selStyle.Render(fit("> "+row, w)))
			case counts[value] == 0:
				lines = append(lines, mutedStyle.Render("  "+row))
			default:
				lines = append(lines, "  "+row)
			}
		}
		return lines
	})
}
