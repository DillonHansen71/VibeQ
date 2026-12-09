package tui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"vibeq/internal/store"
)

func (m Model) openQuestions() []store.InputRequest {
	task := m.selected()
	if task == nil {
		return nil
	}
	var open []store.InputRequest
	for _, in := range inputsFor(m.snap, task.ID) {
		if in.Status == "open" {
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
	m.reload()
}

func plainQuestion(in store.InputRequest) string {
	switch {
	case in.Phase == "plan":
		return "Does this plan cover what you want? You can approve it or suggest a change."
	case in.BlockedTransition == "rework_plan":
		return "A check found a problem. Does this repair sound right, or would you like to change it?"
	case in.IsCheckoutBlock():
		return "Your project has local changes or a Git operation in progress. VibeQ will check again automatically. Would you like help deciding what to do?"
	case in.Summary == "merge conflict":
		return "Two changes affect the same part of the project. Which result would you like to keep?"
	case in.Phase == "merge":
		return "Your change is ready, but delivery paused. Would you like help deciding how to finish it?"
	case in.Phase == "planning" || in.BlockedTransition == "repair_error":
		return "Your assistant couldn’t finish the plan. What should it take into account when it tries again?"
	default:
		return "Work paused before this step finished. What would you like the assistant to try next?"
	}
}

func (m Model) questionLines(in store.InputRequest, width int) []string {
	label := "Your input is needed"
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
	if last.Role == "assistant" {
		add(last.Message)
		if last.Proposal != "" {
			add("Proposed next step · " + last.Proposal)
		}
	} else {
		add(plainQuestion(in))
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
	if len(in.Discussion) > 1 {
		lines = append(lines, "", mutedStyle.Render("Earlier messages"))
		for _, turn := range in.Discussion[:len(in.Discussion)-1] {
			lines = append(lines, turnLines(turn, width)...)
		}
	}
	return lines
}

func turnLines(turn store.Turn, width int) []string {
	who := "Assistant"
	if turn.Role == "user" {
		who = "You"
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
