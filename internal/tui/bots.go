package tui

import (
	"context"
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/bot"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

type botPage int

const (
	botChoose botPage = iota
	botSettings
	botReview
	botDetails
	botRegistration
)

var botKinds = []string{bot.GrokBot, bot.GrokBuild, bot.Local}

type botEditor struct {
	page                          botPage
	cursor, index, scroll         int
	p                             bot.Profile
	project, message, status      string
	token                         string
	reveal, disable, rotate, busy bool
	action                        bot.Registration
	newSettings                   bool
	verified                      bool
}

type botOption struct {
	key, label, description string
}

type clientResult struct {
	editor   *botEditor
	message  string
	verified bool
}

func (m *Model) openBots() {
	m.bots = &botEditor{}
	m.guide = nil
	m.flash = ""
}

func (m *Model) loadBot() {
	s := m.bots
	p, err := bot.ReadProfile(m.repo, botKinds[s.index])
	if err != nil {
		s.message = err.Error()
		return
	}
	if p.Branch == "" {
		p.Branch = m.branch
	}
	*s = botEditor{page: botSettings, index: s.index, p: p, status: p.ListenerStatus(m.repo)}
}

func (s *botEditor) options() []botOption {
	p := s.p
	mode := "Review the plan first"
	if p.Mode == config.Vibing {
		mode = "Start after planning"
	}
	delivery := map[string]string{"local": "Local project", store.DeliverReview: "Open pull requests", store.DeliverGitHub: "Wait for GitHub merges"}[p.Delivery]
	out := []botOption{
		{"branch", "Branch · " + p.Branch, "All requests from this connection use the same branch."},
		{"mode", "Planning · " + mode, "Review plans before assistants edit files, or let them start after planning."},
		{"delivery", "Finish · " + delivery, "GitHub publication always needs a separate approval."},
	}
	grant := func(key, label, why string) {
		mark := "[ ] "
		if slices.Contains(p.Allow, key) {
			mark = "[✓] "
		}
		out = append(out, botOption{key, mark + label, why})
	}
	grant("submit", "Delegate requests", "Can ask your project assistants to work, including starting saved bot requests.")
	grant("reply", "Discuss questions", "Can give guidance and request private conflict fixes. Replies never approve changes.")
	grant("diff", "Read patches", "Can see source changes and file names for its own requests.")
	grant("approve", "Approve plans and repairs", "Can authorize work or retries without asking you first.")
	if p.Delivery == "local" {
		grant("merge", "Approve local merges", "Can put a reviewed change onto your branch without another human decision.")
	} else {
		grant("publish", "Publish GitHub pull requests", "Can send code to GitHub. You still decide whether to merge on GitHub.")
	}
	grant("history", "Read past discussions", "Can read messages and proposals on its own requests, including your answers. Only share conversations you trust this bot to see.")
	if p.Delivery == "local" {
		grant("revise", "Request edits before merge", "Can have an assistant revise its local changes in private. Approval is still required to merge.")
	}
	if p.Kind == bot.GrokBot {
		out = append(out, botOption{"port", fmt.Sprintf("Local port · %d", p.Port), "Use the default unless this port is busy. Use ← or → to change it."})
	}
	label := "Review and enable"
	if p.Enabled {
		label = "Review and save"
	}
	out = append(out, botOption{"save", label, "Review the changes before enabling this connection."})
	if p.Enabled {
		out = append(out, botOption{"details", "Connection details", "See how to connect with your current saved settings."})
		if p.Kind == bot.GrokBot {
			out = append(out, botOption{"rotate", "Replace access key", "Revokes the old key. Existing task history stays available."})
		}
		out = append(out, botOption{"disable", "Turn off", "Stops new bot calls. Existing requests remain in the project."})
	}
	return out
}

func (m Model) botKey(key string) (tea.Model, tea.Cmd) {
	s := m.bots
	if s.busy {
		return m, nil
	}
	if key == "esc" || key == "q" {
		switch s.page {
		case botChoose:
			m.bots = nil
		case botSettings:
			*s = botEditor{index: s.index}
		case botReview:
			s.page, s.scroll, s.message = botSettings, 0, ""
			s.disable, s.rotate = false, false
		case botDetails:
			m.loadBot()
		case botRegistration:
			s.page = botDetails
			s.scroll, s.message = 0, ""
		}
		return m, nil
	}
	move := func(i *int, n int) bool {
		switch key {
		case "up", "k":
			*i = max(0, *i-1)
		case "down", "j":
			*i = min(n-1, *i+1)
		case "home":
			*i = 0
		case "end":
			*i = n - 1
		default:
			return false
		}
		s.message = ""
		return true
	}
	if s.page == botChoose {
		if !move(&s.index, len(botKinds)) && key == "enter" {
			m.loadBot()
		}
		return m, nil
	}
	if s.page == botSettings {
		options := s.options()
		if move(&s.cursor, len(options)) {
			return m, nil
		}
		opt := options[s.cursor]
		if key == "s" {
			opt.key = "save"
		}
		if key == "i" && s.p.Enabled {
			opt.key = "details"
		}
		if !slices.Contains([]string{"enter", " ", "space", "left", "right", "s", "i"}, key) {
			return m, nil
		}
		direction := 1
		if key == "left" {
			direction = -1
		}
		cycle := func(values []string, current string) string {
			if len(values) == 0 {
				return current
			}
			return values[(slices.Index(values, current)+direction+len(values))%len(values)]
		}
		s.message = ""
		p := &s.p
		switch opt.key {
		case "branch":
			p.Branch = cycle(m.branches, p.Branch)
		case "mode":
			p.Mode = cycle([]string{config.Vibes, config.Vibing}, p.Mode)
		case "delivery":
			p.Delivery = cycle([]string{"local", store.DeliverReview, store.DeliverGitHub}, p.Delivery)
			p.Allow = slices.DeleteFunc(p.Allow, func(v string) bool { return v == "merge" || v == "publish" || v == "revise" })
		case "port":
			p.Port = min(65535, max(1024, p.Port+direction))
		case "details":
			m.loadBot()
			if s.p.Enabled {
				s.page = botDetails
			}
		case "save", "disable", "rotate":
			if key != "enter" && key != "s" {
				return m, nil
			}
			if opt.key != "save" {
				// Disable or rotate only the stored settings. Unsaved
				// permission changes must not follow an unrelated action.
				m.loadBot()
				if !s.p.Enabled {
					return m, nil
				}
			}
			s.project = ""
			if opt.key == "save" && s.p.Delivery != "local" {
				project, err := bot.GitHubProject(m.repo)
				if err != nil {
					s.message = err.Error()
					return m, nil
				}
				s.project = project
			}
			s.page, s.scroll = botReview, 0
			s.disable, s.rotate = opt.key == "disable", opt.key == "rotate"
		default:
			if idx := slices.Index(p.Allow, opt.key); idx < 0 {
				p.Allow = append(p.Allow, opt.key)
			} else {
				p.Allow = slices.Delete(p.Allow, idx, idx+1)
			}
		}
		return m, nil
	}
	if key == "up" || key == "down" || key == "pgup" || key == "pgdown" || key == "home" || key == "end" {
		switch key {
		case "up":
			s.scroll = max(0, s.scroll-1)
		case "down":
			s.scroll++
		case "pgup":
			s.scroll = max(0, s.scroll-max(1, m.height-5))
		case "pgdown":
			s.scroll += max(1, m.height-5)
		case "home":
			s.scroll = 0
		case "end":
			s.scroll = 1000
		}
		return m, nil
	}
	switch s.page {
	case botReview:
		if key != "enter" {
			return m, nil
		}
		p := s.p
		p.Enabled = !s.disable
		if s.project != "" {
			p.Project = s.project
		}
		saved, token, err := bot.SaveProfile(m.repo, p, s.rotate)
		if err != nil {
			s.message = err.Error()
			return m, nil
		}
		*s = botEditor{page: botDetails, index: s.index, p: saved, token: token, status: saved.ListenerStatus(m.repo)}
	case botDetails:
		if key == "k" && s.token != "" {
			s.reveal = !s.reveal
			s.scroll = 0
		}
		if s.p.Kind == bot.GrokBuild {
			switch key {
			case "g":
				if s.p.Enabled {
					s.action = bot.Install
					s.newSettings = bot.CanRegisterLocally(m.repo)
					if s.newSettings {
						s.action = bot.InstallLocal
					}
					s.page = botRegistration
				}
			case "r":
				s.newSettings = false
				s.action = bot.Remove
				s.page = botRegistration
			case "v":
				if s.p.Enabled {
					s.action = bot.Check
					return m, s.connectCommand(m.repo)
				}
			}
			s.scroll = 0
		}
	case botRegistration:
		if s.newSettings && slices.Contains([]string{" ", "space", "left", "right"}, key) {
			s.scroll = 0
			if s.action == bot.InstallLocal {
				s.action = bot.Install
			} else {
				s.action = bot.InstallLocal
			}
		}
		if key == "enter" {
			return m, s.connectCommand(m.repo)
		}
	}
	return m, nil
}

func (s *botEditor) connectCommand(repo string) tea.Cmd {
	action := s.action
	s.busy = true
	s.message = "Checking Grok Build…"
	return func() tea.Msg {
		out, err := bot.ConfigureGrokBuild(context.Background(), repo, action)
		if err != nil {
			out = err.Error()
		}
		return clientResult{s, out, action == bot.Check && err == nil}
	}
}
