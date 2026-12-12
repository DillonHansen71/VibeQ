package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
)

type suggestion struct {
	value, description string
}

var commands = []suggestion{
	{"/mode", "Choose a submission mode"},
	{"/motion", "Turn activity animation on or off"},
	{"/branch", "Choose a target branch"},
	{"/assign", "Choose who handles the next request"},
	{"/after", "Start the next request after other changes merge"},
	{"/deliver", "Choose local delivery or GitHub pull requests"},
	{"/board", "View all tasks by stage"},
	{"/batch", "Paste a list and review separate requests"},
	{"/batches", "Track groups of requests and start saved cards"},
	{"/bots", "Connect Grok Bot or a local assistant"},
	{"/list", "Group tasks by branch"},
	{"/filter", "Find cards by state, person, assistant, branch or batch"},
	{"/manage", "Pause, sort, assign or cancel requests before they start"},
	{"/priority", "Set when the next request should start"},
	{"/inbox", "Needs me · Review questions and merges"},
	{"/queue", "See merge order, pull requests and waiting steps"},
	{"/overlaps", "Compare pending edits to the same files"},
	{"/help", "Search for an action or keyboard shortcut"},
	{"/history", "Find tasks and past decisions"},
	{"/discussion", "Find a discussion or open a timeline number"},
	{"/recap", "Since I left · Catch up on changes"},
	{"/notify", "Choose desktop alerts for decisions and completions"},
	{"/parallel", "Set how many tasks work at once"},
	{"/limits", "See active assistants and limit calls or time"},
	{"/merge", "Choose merge approval for new tasks"},
	{"/conflicts", "Choose what happens when two local changes overlap"},
	{"/setup", "Choose assistants for this project"},
	{"/prompts", "Edit instructions for each phase"},
	{"/prs", "Find linked pull requests"},
	{"/tokens", "See project tokens by model"},
	{"/check", "Set or clear the next acceptance check"},
	{"/quit", "Close help"},
}

var modes = []suggestion{
	{config.Vibes, "Approve the initial plan and each repair"},
	{config.Vibing, "Start and retry automatically, then ask for guidance"},
	{config.ModeLabel(config.VibeMax), "Auto-accept plans and merge without verification"},
}

type slashMenu struct {
	command string // Empty while completing the command name.
	options []suggestion
	index   int
	current string
}

func (m Model) slashMenu() *slashMenu {
	text := strings.TrimLeft(m.prompt.Value(), " ")
	if m.detail || m.focus != focusPrompt || !strings.HasPrefix(text, "/") {
		return nil
	}
	command, arg, hasArg := strings.Cut(text, " ")
	menu := &slashMenu{}
	var options []suggestion
	query := strings.ToLower(command)
	if !hasArg {
		options = commands
	} else {
		menu.command = command
		query = strings.TrimSpace(arg)
		switch command {
		case "/deliver":
			menu.current = m.delivery
			if menu.current == "" {
				menu.current = "local"
			}
			options = []suggestion{
				{"local", "Use this project's usual local merge settings"},
				{"review", "Finish when the GitHub pull requests open"},
				{"github", "Wait for verified GitHub merges"},
			}
		case "/priority":
			menu.current = m.priority
			if menu.current == "" {
				menu.current = "normal"
			}
			options = priorities
		case "/assign":
			options, menu.current = m.assignments, m.assign
			if menu.current == "" {
				menu.current = "project"
			}
		case "/mode":
			options, menu.current = modes, config.ModeLabel(m.mode)
			query = strings.ToLower(query)
			if mode, err := config.ParseMode(query); err == nil {
				query = config.ModeLabel(mode)
			}
		case "/parallel":
			menu.current = strconv.Itoa(m.queue.ParallelTasks)
			limits := []int{1, 2, 3, 4, 8}
			for _, candidate := range []string{menu.current, query} {
				if n, err := strconv.Atoi(candidate); err == nil && n > 0 && !slices.Contains(limits, n) {
					limits = append(limits, n)
				}
			}
			slices.Sort(limits)
			for _, n := range limits {
				label := "tasks at once"
				if n == 1 {
					label = "task at a time"
				}
				options = append(options, suggestion{strconv.Itoa(n), label})
			}
		case "/conflicts":
			menu.current = "ask"
			if m.queue.ConflictPolicy == "propose" {
				menu.current = "propose"
			}
			if m.queue.ConflictPolicy == "rework" {
				menu.current = ""
			}
			options = []suggestion{{"ask", "Ask me how to handle the conflict"}, {"propose", "Propose a fix and wait for my approval"}}
		case "/merge":
			menu.current = "manual"
			if m.queue.AutoMerge {
				menu.current = "auto"
			}
			options = []suggestion{{"auto", "Land each validated task when ready"}, {"manual", "Press m to approve a ready task"}}
		case "/prompts":
			options = promptPhases
			query = strings.ToLower(query)
		case "/branch":
			menu.current = m.branch
			for _, name := range m.branches {
				options = append(options, suggestion{value: name})
			}
		default:
			return nil // Free-form arguments belong to the text input.
		}
	}
	for _, option := range options {
		if strings.HasPrefix(option.value, query) {
			if option.value == query || (query == "" && option.value == menu.current) {
				menu.index = len(menu.options)
			}
			menu.options = append(menu.options, option)
		}
	}
	// Keep navigation stable if the worker refreshes the branch list.
	for i, option := range menu.options {
		if option.value == m.slashChoice {
			menu.index = i
			break
		}
	}
	return menu
}

func (m *Model) handleSuggestion(menu *slashMenu, key tea.KeyMsg) bool {
	action := key.String()
	switch action {
	case "esc":
		m.prompt.SetValue("")
		m.slashChoice = ""
		return true
	case "up", "down", "enter", "tab":
	default:
		return false
	}
	if len(menu.options) == 0 {
		return true
	}
	i := menu.index
	switch action {
	case "up", "down":
		step := 1
		if action == "up" {
			step = -1
		}
		i = (i + step + len(menu.options)) % len(menu.options)
		m.slashChoice = menu.options[i].value
	default:
		value := menu.options[i].value
		typed := strings.TrimSpace(m.prompt.Value())
		m.slashChoice = ""
		if menu.command == "" {
			switch value {
			case "/assign":
				m.loadAssignments()
				value += " "
			case "/mode", "/priority", "/branch", "/prompts", "/parallel", "/merge", "/deliver", "/conflicts":
				value += " "
			case "/check":
				// Enter on the complete command retains its clear-override action.
				if action == "tab" || typed != value {
					value += " "
				}
			}
		} else {
			value = menu.command + " " + value
		}
		if action == "enter" && !strings.HasSuffix(value, " ") {
			m.applySlash(value)
			value = ""
		}
		m.prompt.SetValue(value)
		m.prompt.CursorEnd()
	}
	return true
}

func (menu slashMenu) lines(width, limit int) []string {
	if len(menu.options) == 0 {
		return []string{mutedStyle.Render(trunc("No matches · edit the text or press Esc", width))}
	}
	start := max(0, menu.index-limit+1)
	var lines []string
	for i := start; i < min(len(menu.options), start+limit); i++ {
		opt := menu.options[i]
		label := opt.value
		if opt.value == menu.current {
			label += " (current)"
		}
		if opt.description != "" {
			label += "  " + opt.description
		}
		line := "  " + label
		if i == menu.index {
			line = selStyle.Render(trunc("> "+label, width))
		} else {
			line = trunc(line, width)
		}
		lines = append(lines, line)
	}
	return lines
}

// Read the roles when opening the picker, not on every frame. The user's
// normal project routing stays in effect unless they make a one-time choice.
func (m *Model) loadAssignments() {
	cfg, err := config.Load(m.repo)
	if err != nil || cfg.ApplyTeam() != nil {
		cfg = config.Config{}
	}
	m.assignments = roleChoices(cfg)
}

func roleChoices(cfg config.Config) []suggestion {
	roles := []suggestion{
		{"project", "Use this project's usual routing"},
		{"auto", "Let VibeQ assign and split the work"},
	}
	for _, p := range append([]config.Profile{cfg.Profile}, cfg.Profiles...) {
		if p.Name == "" || p.Name == "auto" || p.Name == "project" {
			continue
		}
		desc := p.Description
		if desc == "" && p.Name == "frontend" {
			desc = "Design and frontend"
		}
		if desc == "" && p.Name == cfg.Profile.Name {
			desc = "General work"
		}
		if p.Harness != "" && p.Harness != "command" {
			desc = strings.TrimSpace(desc + " · " + assistantName(p.Harness))
		}
		roles = append(roles, suggestion{p.Name, oneLine(outputText(desc))})
	}
	return roles
}
