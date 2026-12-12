package tui

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/config"
)

var teamRoles = []struct{ key, label string }{
	{"general", "General work"},
	{"frontend", "Design and frontend"},
	{"planning", "Making plans"},
	{"review", "Reviewing changes"},
	{"repair", "Fixing failed checks"},
}

type setupPage int

const (
	rolesPage setupPage = iota
	assistantPage
	modelPage
	customModelPage
	effortPage
	customHarnessPage
	customEffortPage
)

type setupEditor struct {
	team         config.Team
	available    []string
	additions    []string
	catalogs     map[string]config.ModelCatalog
	loading      map[string]bool
	page         setupPage
	role, cursor int
	draft        config.Assistant
	custom       textinput.Model
	message      string
}

func (m *Model) OpenSetup() {
	cfg, err := config.Load(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	team := cfg.Team
	if team == nil {
		name := "codex"
		if len(cfg.Discovered) > 0 {
			name = cfg.Discovered[0]
		}
		team = config.Team{"general": {Assistant: name}}
	}
	names := slices.Clone(cfg.Discovered)
	for _, name := range cfg.Harnesses {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	m.setup = &setupEditor{team: team, available: names, catalogs: map[string]config.ModelCatalog{}, loading: map[string]bool{}}
	if len(cfg.Discovered) == 0 {
		m.setup.message = "Choose a role to add your installed assistant."
	}
	m.guide = nil
}

func inherited(role string) string {
	if role == "repair" {
		return "Same as the assistant doing the work"
	}
	return "Same as general work"
}

func assistantName(name string) string {
	switch name {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "grok":
		return "Grok"
	case "opencode":
		return "OpenCode"
	default:
		return name
	}
}

func (s *setupEditor) harnesses() []string {
	names := slices.Clone(s.available)
	for _, role := range teamRoles {
		if name := s.team[role.key].Assistant; name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

const addHarness = "Add an installed assistant…"
const manualEffort = "Enter an effort level"

func (s *setupEditor) options() []string {
	switch s.page {
	case rolesPage:
		var rows []string
		for _, role := range teamRoles {
			label := inherited(role.key)
			if a, ok := s.team[role.key]; ok {
				label = assistantName(a.Assistant)
				if a.Model != "" {
					label += " · " + a.Model
				}
				if a.Effort != "" {
					label += " · " + a.Effort + " effort"
				}
			}
			rows = append(rows, role.label+"    "+label)
		}
		return append(rows, "Save settings")
	case assistantPage:
		var options []string
		for _, name := range s.harnesses() {
			options = append(options, assistantName(name))
		}
		options = append(options, addHarness)
		if s.role != 0 {
			options = append(options, inherited(teamRoles[s.role].key))
		}
		return options
	case modelPage:
		options := []string{"Assistant default"}
		catalog := s.catalogs[s.draft.Assistant]
		options = append(options, catalog.Models...)
		if s.draft.Model != "" && !slices.Contains(options, s.draft.Model) {
			options = append(options, s.draft.Model)
		}
		return append(options, "Enter a model name")
	case effortPage:
		options := []string{"Assistant default"}
		levels := s.catalogs[s.draft.Assistant].Efforts[s.draft.Model]
		options = append(options, levels...)
		if levels == nil {
			if s.draft.Effort != "" {
				options = append(options, s.draft.Effort)
			}
			options = append(options, manualEffort)
		}
		return options
	}
	return nil
}

func (s *setupEditor) selectPage(page setupPage, value string) {
	s.page = page
	s.cursor = max(0, slices.Index(s.options(), value))
}

func (m Model) setupKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.setup
	key := msg.String()
	if key == "esc" {
		switch s.page {
		case rolesPage:
			m.setup = nil
			m.flash = "Setup closed without saving"
		case assistantPage:
			s.page, s.cursor = rolesPage, s.role
		case modelPage:
			s.selectPage(assistantPage, assistantName(s.draft.Assistant))
		case customHarnessPage:
			s.selectPage(assistantPage, addHarness)
		case customEffortPage:
			s.selectPage(effortPage, manualEffort)
		case customModelPage, effortPage:
			s.selectPage(modelPage, s.draft.Model)
		}
		return m, nil
	}
	if s.textPage() {
		if key == "enter" {
			value := strings.TrimSpace(s.custom.Value())
			switch s.page {
			case customHarnessPage:
				if !config.ValidExecutable(value) {
					s.message = "Enter an executable name or its full path."
					return m, nil
				}
				if _, err := exec.LookPath(value); err != nil {
					s.message = "Could not find that executable. Check its name or full path."
					return m, nil
				}
				if !slices.Contains(s.available, value) {
					s.available = append(s.available, value)
					s.additions = append(s.additions, value)
				}
				return m, m.chooseHarness(value)
			case customModelPage:
				if s.draft.Model != value {
					s.draft.Effort = ""
				}
				s.draft.Model = value
				s.selectPage(effortPage, s.draft.Effort)
			case customEffortPage:
				s.draft.Effort = value
				s.finishRole()
			}
			return m, nil
		}
		var cmd tea.Cmd
		s.custom, cmd = s.custom.Update(msg)
		return m, cmd
	}
	rows := s.options()
	switch key {
	case "down", "j":
		s.cursor = (s.cursor + 1) % len(rows)
	case "up", "k":
		s.cursor = (s.cursor + len(rows) - 1) % len(rows)
	case "enter":
		selected := rows[s.cursor]
		switch s.page {
		case rolesPage:
			if s.cursor == len(teamRoles) {
				if err := config.SaveSetup(m.repo, s.team, s.additions); err != nil {
					s.message = err.Error()
					return m, nil
				}
				m.setup = nil
				m.needsSetup = false
				m.flash = "Assistant settings saved for new tasks"
				var missing []string
				for _, role := range teamRoles {
					a, ok := s.team[role.key]
					_, lookErr := exec.LookPath(a.Assistant)
					if ok && lookErr != nil && !slices.Contains(missing, assistantName(a.Assistant)) {
						missing = append(missing, assistantName(a.Assistant))
					}
				}
				if len(missing) > 0 {
					m.flash = "Settings saved. Install " + strings.Join(missing, " and ") + " and sign in before using it."
				}
				return m, nil
			}
			s.role = s.cursor
			role := teamRoles[s.role].key
			s.draft = s.team[role]
			start := inherited(role)
			if s.draft.Assistant != "" {
				start = assistantName(s.draft.Assistant)
			}
			s.selectPage(assistantPage, start)
		case assistantPage:
			if selected == inherited(teamRoles[s.role].key) {
				delete(s.team, teamRoles[s.role].key)
				s.page, s.cursor = rolesPage, s.role
				return m, nil
			}
			if selected == addHarness {
				return m, s.startText(customHarnessPage, "", m.width)
			}
			return m, m.chooseHarness(s.harnesses()[s.cursor])
		case modelPage:
			if selected == "Enter a model name" {
				return m, s.startText(customModelPage, s.draft.Model, m.width)
			}
			if s.cursor == 0 {
				selected = ""
			}
			if selected != s.draft.Model {
				s.draft.Effort = ""
			}
			s.draft.Model = selected
			s.selectPage(effortPage, s.draft.Effort)
		case effortPage:
			if selected == manualEffort {
				return m, s.startText(customEffortPage, s.draft.Effort, m.width)
			}
			s.draft.Effort = selected
			if s.cursor == 0 {
				s.draft.Effort = ""
			}
			s.finishRole()
		}
	}
	return m, nil
}

func (s *setupEditor) view(width, height int) string {
	title := "Choose your assistants"
	hint := "General work covers every step unless you choose another assistant below."
	role := teamRoles[s.role].label
	switch s.page {
	case assistantPage:
		title = role
		hint = "Which assistant should do this?"
	case modelPage:
		title = role + " · " + assistantName(s.draft.Assistant)
		hint = "Which model? Choose the default if you’re unsure."
	case customHarnessPage:
		title = role
		hint = "Enter its terminal command name or full executable path."
	case customEffortPage:
		title = role
		hint = "Enter the effort level your assistant accepts."
	case customModelPage:
		title = role
		hint = "Type the model name from your assistant account."
	case effortPage:
		title = role
		hint = "How much effort? Higher effort can take longer."
		if s.draft.Model == "" && s.catalogs[s.draft.Assistant].Efforts[""] == nil {
			hint = "Choose a named model to see its reported effort levels."
		}
	}
	expanded := s.page == rolesPage && width >= 58 && height >= 18
	heading := masthead(title, width, expanded, 0)
	lines := append(strings.Split(heading, "\n"), trunc(hint, width))
	if (s.page == modelPage || s.page == effortPage) && s.loading[s.draft.Assistant] {
		lines = append(lines, trunc("Reading choices from "+assistantName(s.draft.Assistant)+"…", width))
	}
	if s.message != "" {
		lines = append(lines, trunc(s.message, width))
	}
	footer := "↑↓ choose · Enter select · Esc back"
	if s.page == rolesPage {
		footer = "↑↓ choose · Enter edit or save · Esc cancel"
	}
	if s.textPage() {
		lines = append(lines, s.custom.View())
		footer = "Enter continue · Esc back"
	} else {
		rows := s.options()
		limit := max(1, height-len(lines)-1)
		start := max(0, s.cursor-limit+1)
		for i := start; i < min(len(rows), start+limit); i++ {
			label := rows[i]
			if s.page == modelPage && i == 0 {
				if name := s.catalogs[s.draft.Assistant].Default; name != "" {
					label += " · " + name
				}
			}
			if s.page == assistantPage && i < len(s.harnesses()) {
				if _, err := exec.LookPath(s.harnesses()[i]); err != nil {
					label = fmt.Sprintf("%s (not installed)", label)
				}
			}
			if i == s.cursor {
				lines = append(lines, selStyle.Render(trunc("> "+label, width)))
			} else {
				lines = append(lines, trunc("  "+label, width))
			}
		}
	}
	return strings.Join(append(lines, trunc(footer, width)), "\n")
}

func (s *setupEditor) textPage() bool {
	return s.page == customModelPage || s.page == customEffortPage || s.page == customHarnessPage
}
func (s *setupEditor) startText(page setupPage, value string, width int) tea.Cmd {
	s.page = page
	s.message = ""
	s.custom = textinput.New()
	s.custom.Width = max(1, width-4)
	s.custom.SetValue(value)
	return s.custom.Focus()
}
func (s *setupEditor) finishRole() {
	s.team[teamRoles[s.role].key] = s.draft
	s.message = ""
	s.page, s.cursor = rolesPage, s.role
}

type catalogMsg struct {
	editor  *setupEditor
	harness string
	catalog config.ModelCatalog
}

func (m *Model) chooseHarness(name string) tea.Cmd {
	s := m.setup
	if s.draft.Assistant != name {
		s.draft = config.Assistant{Assistant: name}
	}
	s.message = ""
	s.selectPage(modelPage, s.draft.Model)
	if _, ok := s.catalogs[name]; ok || s.loading[name] {
		return nil
	}
	s.loading[name] = true
	repo := m.repo
	return func() tea.Msg { return catalogMsg{s, name, config.LoadCatalog(repo, name)} }
}
