package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type guideState struct {
	search        textinput.Model
	group, cursor int
	task          string
	choices       *slashMenu
	topic         *guideEntry
	scroll        int
}

func (m *Model) openGuide(query string) tea.Cmd {
	input := textinput.New()
	input.CharLimit = 100
	input.Prompt = "Find  "
	input.Placeholder = "Try “merge conflict” or “Grok Bot”"
	input.Width = max(1, m.width-7)
	input.SetValue(query)
	input.CursorEnd()
	g := &guideState{search: input}
	if t := m.selected(); m.detail && t != nil {
		g.task = t.ID
		g.group = slices.Index(guideGroups, "Task")
		g.search.Placeholder = "Try “review” or “timeline”"
	}
	m.prompt.Blur()
	m.guide = g
	return g.search.Focus()
}

func (m *Model) closeGuide() tea.Cmd {
	m.guide = nil
	if !m.detail && m.focus == focusPrompt {
		return m.prompt.Focus()
	}
	return nil
}

var guideKeywords = map[string]string{
	"/board":     "kanban columns stages swimlanes",
	"/batch":     "bulk import multiple repeats duplicates overlap collision combine goals",
	"/overlaps":  "collision conflicts same files requests compare patches",
	"/batches":   "group progress",
	"/inbox":     "needs me input blocked reply approve",
	"/bots":      "MCP connector token key",
	"/manage":    "resume reassign restore move stop",
	"/setup":     "team models harnesses",
	"/limits":    "assistant usage timeouts active calls busy capacity concurrency waiting",
	"/assign":    "role agent split delegate",
	"/conflicts": "resolve repair fix",
	"/notify":    "notifications alerts",
	"/prs":       "github pr",
	"/history":   "search filter people dates",
	"/check":     "test criteria",
	"v":          "summary checks",
	"d":          "diff patch",
}

func (g *guideState) matches() []guideEntry {
	category := guideGroups[g.group]
	terms := strings.Fields(strings.ToLower(g.search.Value()))
	query := strings.Join(terms, " ")
	var groups [4][]guideEntry
	hasAll := func(text string) bool {
		return !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(text, term) })
	}
	for _, e := range guideEntries {
		if category != "All" && category != e.group {
			continue
		}
		rank := 0
		if query != "" {
			action := strings.ToLower(e.action)
			title := strings.ToLower(e.title)
			switch {
			case query == action || query == strings.TrimPrefix(action, "/") || query == strings.ToLower(e.shortcut) || query == title:
			case hasAll(title + " " + action):
				rank = 1
			case hasAll(title + " " + action + " " + guideKeywords[e.action]):
				rank = 2
			case hasAll(strings.ToLower(strings.Join([]string{title, action, e.shortcut, e.description, e.group, guideKeywords[e.action]}, " "))):
				rank = 3
			default:
				continue
			}
		}
		groups[rank] = append(groups[rank], e)
	}
	return slices.Concat(groups[:]...)
}

func (e guideEntry) keyHint() string {
	keys := e.shortcut
	if strings.HasPrefix(e.action, "/") {
		if keys != "" {
			keys += " · "
		}
		keys += e.action
	}
	return keys
}

// Reuse the actual slash picker so settings, names and current values
// cannot drift between the guide and the command menu. Give it a separate
// input so F1 never replaces a draft with a slash command.
func (m Model) guideChoices(action string) *slashMenu {
	m.focus = focusPrompt
	m.prompt = textinput.New()
	m.prompt.SetValue(action + " ")
	m.slashChoice = ""
	if action == "/assign" {
		m.loadAssignments()
	}
	return m.slashMenu()
}

func (m Model) useGuideEntry(e guideEntry) (tea.Model, tea.Cmd) {
	g := m.guide
	g.topic = &e
	g.scroll = 0
	if e.action == "" || e.action == "/check" || e.action == "/motion" {
		return m, nil
	}
	if e.group == "Task" {
		t := m.selected()
		if !m.detail || t == nil || t.ID != g.task {
			return m, nil
		}
		// No shortcut that accepts, retries, delivers or sends text
		// belongs in the list of actions that help can launch.
		switch e.action {
		case "v", "d", "t", "p", "o", "l", "f", "R", "z", "w":
			m.closeGuide()
			return m.onDetailKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(e.action)})
		}
		return m, nil
	}
	if menu := m.guideChoices(e.action); menu != nil && len(menu.options) > 0 {
		g.choices = menu
		return m, nil
	}
	switch e.action {
	case "/board", "/filter", "/list", "/inbox", "/queue", "/overlaps", "/manage", "/history", "/recap", "/prs", "/discussion", "/tokens", "/setup", "/bots", "/notify", "/limits", "/after", "/batches", "/batch":
		m.closeGuide()
		if e.action == "/batch" {
			m.openBatch(m.prompt.Value())
		} else {
			m.applySlash(e.action)
		}
	}
	return m, nil
}

func (m Model) guideKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	g := m.guide
	k := key.String()
	if k == "f1" {
		cmd := m.closeGuide()
		return m, cmd
	}
	if k == "esc" {
		if g.topic != nil {
			g.topic, g.choices = nil, nil
			return m, nil
		}
		cmd := m.closeGuide()
		return m, cmd
	}
	if menu := g.choices; menu != nil {
		if k == "enter" {
			value := menu.options[menu.index].value
			cmd := m.closeGuide()
			m.applySlash(menu.command + " " + value)
			return m, cmd
		}
		menu.index = moveChoice(menu.index, len(menu.options), k)
		return m, nil
	}
	if g.topic != nil {
		if k == "enter" {
			g.topic = nil
		} else {
			g.scroll = moveChoice(g.scroll, 1<<20, k)
		}
		return m, nil
	}
	switch k {
	case "tab", "shift+tab":
		if g.task == "" {
			step := 1
			if k == "shift+tab" {
				step = -1
			}
			g.group = (g.group + step + len(guideGroups)) % len(guideGroups)
			g.cursor = 0
		}
	case "down", "up", "pgdown", "pgup", "home", "end":
		g.cursor = moveChoice(g.cursor, len(g.matches()), k)
	case "enter":
		switch strings.TrimSpace(strings.ToLower(g.search.Value())) {
		case "/q", "/quit", "/help", "/h":
			cmd := m.closeGuide()
			return m, cmd
		}
		if entries := g.matches(); len(entries) > 0 {
			return m.useGuideEntry(entries[g.cursor])
		}
	default:
		return m.updateGuideSearch(key)
	}
	return m, nil
}

func (m Model) updateGuideSearch(msg tea.Msg) (tea.Model, tea.Cmd) {
	g := m.guide
	if g.topic != nil {
		return m, nil
	}
	old := g.search.Value()
	var cmd tea.Cmd
	g.search, cmd = g.search.Update(msg)
	if g.search.Value() != old {
		g.cursor = 0
	}
	return m, cmd
}

func (g *guideState) view(w, h int) string {
	w = max(w, 1)
	if g.topic != nil {
		return g.topicView(w, h)
	}
	entries := g.matches()
	heading := "Help · Find an action"
	if g.task != "" {
		heading = "Help · Task shortcuts"
	}
	hint := "Type to find · ↑↓ choose · Enter open · Tab topics · Esc back"
	if g.task != "" {
		hint = "Type to find · ↑↓ choose · Enter open · Esc back"
	}
	if w < 60 {
		hint = "↑↓ choose · Enter open · Esc back"
	}
	if w < 34 {
		hint = "Enter open · Esc back"
	}
	category := guideGroups[g.group]
	tabs := slices.Clone(guideGroups)
	tabs[g.group] = "[" + category + "]"
	groups := strings.Join(tabs, "  ")
	if ansi.StringWidth(groups) > w || g.task != "" {
		groups = "[" + category + "]"
		if g.task == "" {
			groups += " · Tab to change topic"
		}
	}
	top := []string{masthead(heading, w, false, 0), g.search.View(), mutedStyle.Render(groups), ruleStyle.Render(strings.Repeat("─", w))}
	foot := []string{ruleStyle.Render(strings.Repeat("─", w))}
	if len(entries) > 0 {
		selected := entries[g.cursor]
		title := fmt.Sprintf("%d/%d · %s", g.cursor+1, len(entries), selected.keyHint())
		if h >= 12 {
			foot = append(foot, pendStyle.Render(title))
			description := ansi.Hardwrap(ansi.Wordwrap(selected.description, w, ""), w, true)
			lines := strings.Split(description, "\n")
			for i := range min(3, max(1, h-11)) {
				text := ""
				if i < len(lines) {
					text = lines[i]
				}
				foot = append(foot, text)
			}
		} else {
			foot = append(foot, pendStyle.Render(title))
		}
	} else {
		foot = append(foot, mutedStyle.Render("No matches · Ctrl+U to clear"))
	}
	foot = append(foot, mutedStyle.Render(hint))
	return panel(w, h, top, foot, func(limit int) []string {
		if len(entries) == 0 {
			return []string{"Try another phrase or topic."}
		}
		start := max(0, min(g.cursor-limit/2, len(entries)-limit))
		var lines []string
		for i := start; i < min(start+limit, len(entries)); i++ {
			e := entries[i]
			label := e.title
			key := e.keyHint()
			if ansi.StringWidth(label)+ansi.StringWidth(key)+5 <= w {
				label = fit(label, w-ansi.StringWidth(key)-3)
			} else {
				key = ""
			}
			if i == g.cursor {
				lines = append(lines, selStyle.Render(fit("> "+label+key, w)))
			} else {
				lines = append(lines, "  "+label+mutedStyle.Render(key))
			}
		}
		return lines
	})
}

func (g *guideState) topicView(w, h int) string {
	e := g.topic
	heading := []string{masthead("Help · "+e.group, w, false, 0), titleStyle.Render(e.title), pendStyle.Render(e.keyHint()), ruleStyle.Render(strings.Repeat("─", w))}
	hint := "↑↓ scroll · Esc back"
	if g.choices != nil {
		hint = "↑↓ choose · Enter select · Esc back"
	}
	foot := []string{ruleStyle.Render(strings.Repeat("─", w)), mutedStyle.Render(hint)}
	return panel(w, h, heading, foot, func(limit int) []string {
		if g.choices != nil {
			var rows []choiceRow
			for _, o := range g.choices.options {
				label := o.value
				if g.choices.command == "/assign" {
					label = displayedRole(label)
				}
				if o.value == g.choices.current {
					label += " (current)"
				}
				rows = append(rows, choiceRow{label, o.description})
			}
			return renderChoiceRows(rows, g.choices.index, w, limit)
		}
		body := e.description
		if e.group == "Task" && g.task == "" {
			body = "Select a card from the board or list and press Enter.\n\n" + body
		}
		lines := strings.Split(ansi.Hardwrap(ansi.Wordwrap(body, w, ""), w, true), "\n")
		g.scroll = min(g.scroll, max(0, len(lines)-limit))
		return lines[g.scroll:]
	})
}
