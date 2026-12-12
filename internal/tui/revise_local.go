package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/store"
)

func (m Model) editableChange() (store.Decision, bool) {
	t := m.selected()
	if t == nil || t.Hosted() {
		return store.Decision{}, false
	}
	if m.inbox.open {
		d := m.inbox.selected()
		return d, d.Kind == "merge" && d.Candidate != ""
	}
	if _, asking := m.question(); asking {
		return store.Decision{}, false
	}
	for _, d := range m.inbox.items {
		if d.ParentID == t.ID && d.SubtaskID == m.childID && d.Kind == "merge" && d.Candidate != "" {
			return d, true
		}
	}
	return store.Decision{}, false
}

func (m *Model) editLocal(d store.Decision) tea.Cmd {
	m.revisionID = "edit:" + d.ID
	m.flash = ""
	m.revision = textinput.New()
	m.revision.CharLimit = 4000
	m.revision.Prompt = "Edit> "
	m.revision.Placeholder = "What should change before merging?"
	m.revision.Width = max(1, m.width-12)
	return m.revision.Focus()
}

func (m *Model) sendLocalEdit(feedback string) {
	d, ok := m.editableChange()
	if !ok || strings.TrimPrefix(m.revisionID, "edit:") != d.ID {
		m.flash = "This version changed. Return to the inbox and review the latest change."
		return
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	if err := st.RequestLocalRevision(d, feedback); err != nil {
		m.flash = err.Error()
		return
	}
	m.revisionID = ""
	m.flash = "Revision requested. Review the result before merging."
	m.reload()
}

func (m Model) revisionNotice(t store.Task) string {
	if t.Revising {
		return "Revision in progress. Showing the previous version."
	}
	if len(t.Subtasks) == 0 && t.AwaitingMerge() {
		return store.RevisionNotice(t.Phases, t.CandidateCommit)
	}
	for _, sub := range t.Subtasks {
		if sub.ID == m.childID && sub.AwaitingMerge() {
			return store.RevisionNotice(sub.Phases, sub.CandidateCommit)
		}
	}
	return ""
}
