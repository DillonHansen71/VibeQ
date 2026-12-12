package tui

import (
	"os/exec"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

func (m *Model) chooseDelivery(arg string) {
	switch arg {
	case "local":
		m.delivery = ""
		m.flash = "Next request · project merge settings"
	case store.DeliverReview, store.DeliverGitHub:
		origin, err := gitx.GitHubOrigin(m.repo)
		if err != nil {
			m.flash = err.Error()
			return
		}
		if _, err := exec.LookPath("gh"); err != nil {
			m.flash = "Install GitHub CLI and sign in to open pull requests"
			return
		}
		m.delivery = arg
		m.flash = "Next request · " + origin.Project + " · Approve each PR in Needs me"
	default:
		m.flash = "Choose local, review or github in /deliver"
	}
}

func (m *Model) openTaskDecision() {
	t := m.selected()
	if t == nil {
		return
	}
	id := t.ID
	if !slices.ContainsFunc(m.inbox.items, func(d store.Decision) bool { return d.ParentID == id }) {
		m.flash = "No decisions for this request"
		return
	}
	m.detail = false
	m.openInbox()
	for i, d := range m.inbox.items {
		if d.ParentID == id {
			m.inbox.cursor = i
			m.openDetail()
			break
		}
	}
}

func (m Model) deliveryLines(t store.Task, width int) []string {
	var lines []string
	add := func(line string) {
		wrapped := ansi.Hardwrap(oneLine(outputText(line)), max(1, width), true)
		lines = append(lines, strings.Split(wrapped, "\n")...)
	}
	d := m.inbox.selected()
	if m.inbox.open && d.Project != "" {
		add(d.Message)
		if d.Proposal != "" {
			add(d.Proposal)
		}
		if d.Candidate != "" {
			add("Revision · " + shortHash(d.Candidate))
		}
	} else {
		goal := "Verify merges on GitHub"
		if t.Delivery == store.DeliverReview {
			goal = "Open pull requests"
		}
		add(goal + " · " + t.Project)
		for _, p := range t.Publications {
			if d, ok := t.PublicationDecision(p); ok {
				label := "Needs me"
				if d.SubtaskKey != "" {
					label += " · " + d.SubtaskKey
				}
				add(label + " · " + d.Message)
			}
		}
	}
	return append(lines, "")
}

func (m Model) publicationFooter() string {
	switch m.inbox.selected().Action {
	case "merge_github":
		return "m review GitHub merge · p feedback · d changes · Esc inbox"
	case "publish":
		if m.inbox.selected().ReviewURL != "" {
			return "u review publication · d changes · p keep published PR · Esc inbox"
		}
		return "u review publication · d changes · l activity · Esc inbox"
	case "verify":
		return "r retry verification · p PR · l activity · Esc inbox"
	case "recheck":
		return "p inspect outside edits · g refresh GitHub · Esc inbox"
	default:
		return "p read feedback · g refresh GitHub · d changes · Esc inbox"
	}
}

// Keep the confirmation tied to the displayed revision. A worker refresh
// or a second TUI must not turn Enter into approval of a different request.
func (m Model) confirmPublishKey(key string) (tea.Model, tea.Cmd) {
	d := m.inbox.selected()
	if key == "esc" || key == "q" || d.ID != m.confirmPublication || d.Kind != "publish" {
		m.confirmPublication = ""
		return m, nil
	}
	switch key {
	case "enter":
		m.confirmPublication = ""
		m.queuePublication(d)
	default:
		if m.publicationReading != nil {
			m.publicationReading.move(key, true)
		}
	}
	return m, nil
}

func (m *Model) queuePublication(d store.Decision) {
	st, err := store.Open(m.repo)
	if err == nil {
		err = st.RespondPublication(d)
		st.Close()
	}
	m.reload()
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "Queued for publication on GitHub"
	if d.Action == "verify" {
		m.flash = "Checking the merged result again"
	}
}

func (m Model) publishView(width, limit int) string {
	d := m.inbox.selected()
	task := m.selected()
	if task == nil || d.ID != m.confirmPublication {
		return trunc("This request changed. Press Esc.", width)
	}
	work := d.SubtaskID
	if work == "" {
		work = d.ParentID
	}
	p, ok := task.Publication(work)
	if !ok {
		return trunc("This request changed. Press Esc.", width)
	}
	action := "Open a pull request on GitHub?"
	if p.URL != "" {
		action = "Update this GitHub pull request?"
	}
	text := []string{
		action,
		"Destination · " + task.Project + " · " + p.Branch() + " → " + task.TargetBranch,
		"Title · " + p.Title,
		"Revision · " + shortHash(p.Candidate),
		m.reviewScope(*task).CheckSummary(),
		"",
		m.changeSummary,
		"",
		"GitHub will receive this code on a separate branch. The target branch stays unchanged.",
	}
	if p.URL != "" {
		text = append(text, p.URL)
	}
	if task.Mode == config.VibeMax {
		text[4] = "Review and checks were skipped."
	}
	return m.publicationReading.view(width, limit, text)
}
