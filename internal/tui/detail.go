package tui

import (
	"fmt"
	"strings"

	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

func taskName(prompt string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return name
}

// Refresh Git evidence only when the selected task's candidates change.
func (m *Model) refreshSummary() {
	task := m.selected()
	if !m.detail || task == nil {
		return
	}
	key := task.ID + task.CandidateCommit + task.Status
	for _, sub := range task.Subtasks {
		key += sub.ID + sub.CandidateCommit + sub.Status
	}
	if key == m.summaryKey {
		return
	}
	m.summaryKey = key
	var lines []string
	add := func(label, base, commit, landing, child string, phases []store.PhaseAttempt) {
		if summary := workSummary(phases); summary != "" {
			lines = append(lines, label+summary)
		}
		if landing != "" {
			for _, a := range m.snap.Merges {
				if a.ParentID == task.ID && a.SubtaskID == child && a.LandingCommit == landing && a.Status == "delivered" {
					base, commit = a.ExpectedCommit, landing
					break
				}
			}
		}
		if commit == "" {
			return
		}
		changes, err := gitx.ChangedFiles(m.repo, base, commit)
		if err != nil {
			lines = append(lines, label+"commit "+shortHash(commit))
			return
		}
		if len(changes) == 0 {
			lines = append(lines, label+"No file changes")
			return
		}
		text := strings.Join(changes[:min(4, len(changes))], ", ")
		if len(changes) > 4 {
			text += fmt.Sprintf(" and %d more", len(changes)-4)
		}
		lines = append(lines, label+text)
	}
	if len(task.Subtasks) == 0 {
		add("", task.BaseCommit, task.CandidateCommit, task.LandingCommit, "", task.Phases)
	}
	for _, sub := range task.Subtasks {
		add(sub.Key+" · ", sub.BaseCommit, sub.CandidateCommit, sub.LandingCommit, sub.ID, sub.Phases)
	}
	if len(lines) == 0 {
		switch {
		case len(task.Subtasks) > 0:
			lines = append(lines, fmt.Sprintf("Routed into %d deliverables. No changes committed yet.", len(task.Subtasks)))
		case task.Status == "queued":
			lines = append(lines, "Waiting for the worker.")
		default:
			lines = append(lines, "No changes committed yet.")
		}
	}
	m.changeSummary = strings.Join(lines, "\n")
}

// Work commands can report a concise outcome alongside their normal output.
func workSummary(phases []store.PhaseAttempt) string {
	for i := len(phases) - 1; i >= 0; i-- {
		p := phases[i]
		if p.Status != "passed" || (p.Phase != "work" && p.Phase != "rework") {
			continue
		}
		for _, line := range strings.Split(p.Evidence, "\n") {
			if summary, ok := strings.CutPrefix(line, "VIBEQ_SUMMARY="); ok && strings.TrimSpace(summary) != "" {
				return trunc(strings.TrimSpace(summary), 240)
			}
		}
	}
	return ""
}
