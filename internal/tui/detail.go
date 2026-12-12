package tui

import (
	"fmt"
	"strings"

	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

func taskName(prompt string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return oneLine(outputText(name))
}

// An inbox decision belongs to one change. Keep other parts of the
// request out of its diff and verification summary.
func (m Model) reviewScope(task store.Task) store.Task {
	if !m.inbox.open {
		return task
	}
	child := m.inbox.selected().SubtaskID
	if child == "" {
		return task
	}
	for i, sub := range task.Subtasks {
		if sub.ID == child {
			task.Subtasks = task.Subtasks[i : i+1]
			task.Phases = nil
			break
		}
	}
	return task
}

// Refresh Git evidence only when the selected task's candidates change.
func (m *Model) refreshSummary() {
	selected := m.selected()
	if !m.detail || selected == nil {
		return
	}
	task := m.reviewScope(*selected)
	key := task.ID + task.CandidateCommit + task.Status + task.LandingCommit
	for _, sub := range task.Subtasks {
		key += sub.ID + sub.CandidateCommit + sub.Status + sub.LandingCommit
	}
	if key == m.summaryKey {
		return
	}
	m.summaryKey = key
	m.preview = nil
	m.changes = m.snap.Changes(task)
	var lines []string
	for _, c := range m.changes {
		label := ""
		if c.Label != "" {
			label = oneLine(outputText(c.Label)) + " · "
		}
		if summary := trunc(oneLine(outputText(store.WorkSummary(c.Phases, c.Commit))), 240); summary != "" {
			lines = append(lines, label+summary)
		}
		changes, err := gitx.ChangedFiles(m.repo, c.Base, c.Commit)
		if err != nil {
			lines = append(lines, label+"commit "+shortHash(c.Commit))
			continue
		}
		if len(changes) == 0 {
			lines = append(lines, label+"No file changes")
			continue
		}
		text := strings.Join(changes[:min(4, len(changes))], ", ")
		if len(changes) > 4 {
			text += fmt.Sprintf(" and %d more", len(changes)-4)
		}
		lines = append(lines, label+oneLine(outputText(text)))
	}
	if len(lines) == 0 {
		switch {
		case m.inbox.open && m.inbox.selected().SubtaskID != "":
			lines = append(lines, "No changes committed for this part yet.")
		case len(task.Subtasks) > 0:
			lines = append(lines, fmt.Sprintf("Routed into %d deliverables. No changes committed yet.", len(task.Subtasks)))
		case task.Status == "backlog":
			lines = append(lines, "Saved for later. Press s when you want work to start.")
		case task.Status == "paused":
			lines = append(lines, "Paused. Press z to resume or change this request.")
		case task.Status == "cancelled":
			lines = append(lines, "Cancelled. Press z to restore this request to Backlog.")
		case task.Status == "queued":
			lines = append(lines, "Waiting for the worker.")
		default:
			lines = append(lines, "No changes committed yet.")
		}
	}
	m.changeSummary = strings.Join(lines, "\n")
}
