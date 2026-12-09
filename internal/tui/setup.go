package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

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
)

type setupEditor struct {
	team             config.Team
	available        []string
	codexModels      []string
	catalogRequested bool
	page             setupPage
	role, cursor     int
	draft            config.Assistant
	custom           textinput.Model
	message          string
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
		if !slices.Contains(cfg.Discovered, name) && slices.Contains(cfg.Discovered, "claude") {
			name = "claude"
		}
		team = config.Team{"general": {Assistant: name}}
	}
	m.setup = &setupEditor{team: team, available: cfg.Discovered}
	if !slices.Contains(cfg.Discovered, "codex") && !slices.Contains(cfg.Discovered, "claude") {
		m.setup.message = "Install Claude Code or Codex and sign in to use guided setup."
	}
	m.help = false
}

func inherited(role string) string {
	if role == "repair" {
		return "Same as the assistant doing the work"
	}
	return "Same as general work"
}

func assistantName(name string) string {
	if name == "claude" {
		return "Claude"
	}
	return "Codex"
}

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
		options := []string{"Codex", "Claude"}
		if s.role != 0 {
			options = append(options, inherited(teamRoles[s.role].key))
		}
		return options
	case modelPage:
		options := []string{"Assistant default"}
		if s.draft.Assistant == "claude" {
			options = append(options, "sonnet", "opus", "haiku")
		} else {
			options = append(options, s.codexModels...)
		}
		if s.draft.Model != "" && !slices.Contains(options, s.draft.Model) {
			options = append(options, s.draft.Model)
		}
		return append(options, "Enter a model name")
	case effortPage:
		return []string{"Assistant default", "low", "medium", "high"}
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
		case customModelPage, effortPage:
			s.selectPage(modelPage, s.draft.Model)
		}
		return m, nil
	}
	if s.page == customModelPage {
		if key == "enter" {
			s.draft.Model = strings.TrimSpace(s.custom.Value())
			s.selectPage(effortPage, s.draft.Effort)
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
				if err := config.SaveTeam(m.repo, s.team); err != nil {
					s.message = err.Error()
					return m, nil
				}
				m.setup = nil
				m.flash = "Assistant settings saved for new tasks"
				var missing []string
				for _, role := range teamRoles {
					a, ok := s.team[role.key]
					if ok && !slices.Contains(s.available, a.Assistant) && !slices.Contains(missing, assistantName(a.Assistant)) {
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
			if s.cursor == 2 {
				delete(s.team, teamRoles[s.role].key)
				s.page, s.cursor = rolesPage, s.role
				return m, nil
			}
			name := strings.ToLower(selected)
			if s.draft.Assistant != name {
				s.draft = config.Assistant{Assistant: name}
			}
			s.selectPage(modelPage, s.draft.Model)
			if name == "codex" && !s.catalogRequested {
				s.catalogRequested = true
				return m, s.loadCodexModels
			}
		case modelPage:
			if selected == "Enter a model name" {
				s.page = customModelPage
				s.custom = textinput.New()
				s.custom.CharLimit = 200
				s.custom.Width = max(1, m.width-4)
				s.custom.SetValue(s.draft.Model)
				return m, s.custom.Focus()
			}
			s.draft.Model = selected
			if s.cursor == 0 {
				s.draft.Model = ""
			}
			s.selectPage(effortPage, s.draft.Effort)
		case effortPage:
			s.draft.Effort = selected
			if s.cursor == 0 {
				s.draft.Effort = ""
			}
			s.team[teamRoles[s.role].key] = s.draft
			s.message = ""
			s.page, s.cursor = rolesPage, s.role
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
	case customModelPage:
		title = role
		hint = "Type the model name from your assistant account."
	case effortPage:
		title = role
		hint = "How much effort? Higher effort can take longer."
	}
	expanded := s.page == rolesPage && width >= 58 && height >= 18
	heading := masthead(title, width, expanded, 0)
	lines := append(strings.Split(heading, "\n"), trunc(hint, width))
	if s.message != "" {
		lines = append(lines, trunc(s.message, width))
	}
	footer := "↑↓ choose · Enter select · Esc back"
	if s.page == rolesPage {
		footer = "↑↓ choose · Enter edit or save · Esc cancel"
	}
	if s.page == customModelPage {
		lines = append(lines, s.custom.View())
		footer = "Enter continue · Esc back"
	} else {
		rows := s.options()
		limit := max(1, height-len(lines)-1)
		start := max(0, s.cursor-limit+1)
		for i := start; i < min(len(rows), start+limit); i++ {
			label := rows[i]
			if s.page == assistantPage && i < 2 && !slices.Contains(s.available, strings.ToLower(label)) {
				label = fmt.Sprintf("%s (not installed)", label)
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

// Reading the bundled catalog needs no model account or network connection.
// Older Codex versions still offer the default and manual model choices.
type catalogMsg struct {
	editor *setupEditor
	names  []string
}

func (s *setupEditor) loadCodexModels() tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	msg := catalogMsg{editor: s}
	data, err := exec.CommandContext(ctx, "codex", "debug", "models", "--bundled").Output()
	if err != nil {
		return msg
	}
	var catalog struct {
		Models []struct{ Slug, Visibility string }
	}
	if json.Unmarshal(data, &catalog) != nil {
		return msg
	}
	for _, model := range catalog.Models {
		if model.Slug != "" && model.Visibility == "list" {
			msg.names = append(msg.names, model.Slug)
		}
	}
	return msg
}
