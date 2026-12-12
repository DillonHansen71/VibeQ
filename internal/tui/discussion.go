package tui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

func (m Model) openQuestions() []store.InputRequest {
	task := m.selected()
	if task == nil {
		return nil
	}
	var open []store.InputRequest
	for _, in := range inputsFor(m.snap, task.ID) {
		if in.Status == "open" && (!m.inbox.open || m.inbox.selected().RequestID == in.ID) {
			open = append(open, in)
		}
	}
	return open
}

func (m Model) question() (store.InputRequest, bool) {
	questions := m.openQuestions()
	for _, in := range questions {
		if in.ID == m.planChoice {
			return in, true
		}
	}
	for _, in := range questions {
		if in.AwaitingReply() {
			return in, true
		}
	}
	if len(questions) > 0 {
		return questions[0], true
	}
	return store.InputRequest{}, false
}

func (m *Model) composeReply(in store.InputRequest) tea.Cmd {
	if in.LastTurn().Role == "user" {
		m.flash = "Your assistant is reading your message"
		return nil
	}
	m.replyTo = in
	m.revisionID = "chat:" + in.ID
	m.revision = textinput.New()
	m.revision.Prompt = "You> "
	m.revision.Placeholder = "Ask a question or say what you prefer"
	if in.BlockedTransition == "conflict_fix" {
		m.revision.Placeholder = "Describe how the assistant should revise this fix"
	}
	m.revision.CharLimit = 4000
	m.revision.Width = max(1, m.width-8)
	return m.revision.Focus()
}

func (m *Model) saveDiscussion(in store.InputRequest, message string) {
	st, err := store.Open(m.repo)
	if err == nil {
		defer st.Close()
		if message == "" {
			err = st.AcceptDecision(in)
		} else {
			err = st.Reply(in, message)
		}
	}
	if err != nil {
		if errors.Is(err, store.ErrDiscussionChanged) {
			m.reload()
			if current, ok := m.question(); ok && current.ID == in.ID {
				m.replyTo = current
			} else {
				m.revisionID = ""
			}
		}
		m.flash = err.Error()
		return
	}
	m.revisionID = ""
	m.scroll = 0
	if message == "" {
		m.flash = "Agreed. VibeQ will continue."
	} else {
		m.flash = "Message sent"
	}
	if in.BlockedTransition == "conflict_fix" {
		m.flash = "Preparing another fix for your review"
		if message == "" {
			m.flash = "Fix approved. Checking the target before merging."
			work := in.ParentID
			if in.SubtaskID != "" {
				work = in.SubtaskID
			}
			m.rememberNotice(work, "merge")
		}
	}
	m.reload()
}

func (m Model) questionLines(in store.InputRequest, width int) []string {
	label := "Your input is needed"
	if in.Conflict != nil {
		label = "Two changes overlap"
		if in.Conflict.Resolution != "" {
			label = "Proposed conflict fix"
			if in.FixNotice != "" {
				label = "Previous conflict fix"
			}
		}
	}
	if in.LastTurn().Role == "user" {
		label = "Waiting for your assistant"
	}
	if t := m.selected(); t != nil {
		for _, sub := range t.Subtasks {
			if sub.ID == in.SubtaskID {
				label += " · " + sub.Key
				break
			}
		}
	}
	if qs := m.openQuestions(); len(qs) > 1 {
		for i, q := range qs {
			if q.ID == in.ID {
				label += fmt.Sprintf(" · %d of %d", i+1, len(qs))
				break
			}
		}
	}
	lines := []string{warnStyle.Render(label)}
	add := func(text string) {
		lines = append(lines, strings.Split(lipgloss.NewStyle().Width(width).Render(outputText(text)), "\n")...)
	}
	last := in.LastTurn()
	if c := in.Conflict; c != nil && in.BlockedTransition == "conflict_fix" {
		add(in.Question())
		if c.Resolution != "" {
			add(last.Proposal)
			if t := m.selected(); t != nil && t.Mode != config.VibeMax && in.FixNotice == "" {
				checked := 0
				for _, part := range c.Previous {
					if part.Checked {
						checked++
					}
				}
				note := "Review and request checks passed"
				if checked == 1 {
					note += " · Earlier check passed"
				} else if checked > 1 {
					note += fmt.Sprintf(" · %d earlier checks passed", checked)
				}
				add(note)
			}
			if in.FixNotice == "" {
				add("Proposed version · " + shortHash(c.Resolution))
			} else {
				add("Press x for an updated fix or Enter to describe changes.")
			}
		}
	} else if last.Role == "assistant" {
		add(in.Question())
		if last.Proposal != "" {
			add("Proposed next step · " + last.Proposal)
		}
	} else {
		add(in.PlainQuestion())
		if task := m.selected(); in.Phase == "plan" && task != nil {
			if i := strings.LastIndex(task.Prompt, "\nPlan revision: "); i >= 0 {
				add("Requested change · " + task.Prompt[i+len("\nPlan revision: "):])
			}
		}
		// The underlying planning harness may have already supplied a plan.
		for _, mark := range []string{"\nImplementation plan\n", "\nRework plan\n"} {
			if i := strings.LastIndex(in.Evidence, mark); i >= 0 {
				add(strings.TrimSpace(in.Evidence[i+len(mark):]))
				break
			}
		}
		switch last.Role {
		case "notice":
			add(last.Message)
		case "user":
			add("You · " + last.Message)
			add("Your assistant is reading your message…")
		default:
			add("Your assistant is preparing the question…")
		}
	}
	if c := in.Conflict; c != nil {
		if c.Warning != "" {
			add(c.Warning)
		}
		files := strings.Join(c.Paths[:min(4, len(c.Paths))], ", ")
		if len(c.Paths) > 4 {
			files += fmt.Sprintf(" and %d more", len(c.Paths)-4)
		}
		add("Overlap · " + files)
	}
	if task := m.selected(); in.Phase == "plan" && task != nil && len(task.Subtasks) > 0 {
		lines = append(lines, "", titleStyle.Render("Who will do the work"))
		for _, part := range task.Assignments() {
			by := part.Key + " · " + part.Assignee
			if len(part.DependsOn) > 0 {
				by += " · after " + strings.Join(part.DependsOn, ", ")
			}
			add(by)
			add(part.Deliverable)
		}
	}
	if len(in.Discussion) > 1 {
		lines = append(lines, "", mutedStyle.Render("Earlier messages"))
		for _, turn := range in.Discussion[:len(in.Discussion)-1] {
			lines = append(lines, turnLines(turn, width)...)
		}
	}
	return lines
}

func (m *Model) askForFix(in store.InputRequest) {
	st, err := store.Open(m.repo)
	if err == nil {
		err = st.RequestFix(in, "")
		st.Close()
	}
	m.reload()
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "Preparing a fix for your review"
}

func turnLines(turn store.Turn, width int) []string {
	who := "Assistant"
	if turn.Role == "user" {
		who = "You"
		if turn.Actor != "" {
			who = "Bot · " + turn.Actor
		}
	} else if turn.Role != "assistant" {
		who = "VibeQ"
	}
	text := who + " · " + turn.Message
	if turn.Proposal != "" {
		text += "\nProposed · " + turn.Proposal
	}
	return strings.Split(lipgloss.NewStyle().Width(width).Render(outputText(text)), "\n")
}

func (m *Model) retryQuestion(in store.InputRequest) {
	st, err := store.Open(m.repo)
	if err == nil {
		defer st.Close()
		err = st.RetryQuestion(in)
	}
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "Trying this step again"
	m.reload()
}
