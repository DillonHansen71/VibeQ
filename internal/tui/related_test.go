package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/tui"
)

func TestFollowUpNavigationAndTiming(t *testing.T) {
	repo := initRepo(t)
	id, err := engine.SubmitRequest(repo, engine.Request{Branch: "main", Prompt: "Original mail options", Backlog: true, Mode: config.Vibes})
	if err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	check := func(want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(m.View(), s) {
				t.Fatalf("missing %q in %s", s, m.View())
			}
		}
	}
	typeText(&m, "Preserve this draft")
	press(&m, tea.KeyCtrlF)
	typeText(&m, "Original mail")
	press(&m, tea.KeyEnter)
	typeText(&m, "f")
	check("After merge", "Ctrl+O", "Ctrl+S")
	typeText(&m, "Add the preview")
	press(&m, tea.KeyCtrlS)
	check("Saved follow-up", "R open", "Add the preview")
	typeText(&m, "f")
	press(&m, tea.KeyCtrlO)
	check("Independent")
	submit(&m, "Write help")
	check("Queued follow-up", "2 related requests")
	now := state(t, repo)
	if len(now.Tasks) != 3 || len(now.Tasks[0].Related) != 2 {
		t.Fatal(now.Tasks)
	}
	blocked, independent := now.Tasks[1], now.Tasks[2]
	if blocked.Status != "backlog" || len(blocked.WaitingOn()) != 1 || blocked.FollowUp != id || blocked.Mode != config.Vibes || len(blocked.Related) != 1 || !blocked.Related[0].Original || blocked.Related[0].ID != id || independent.Status != "queued" || len(independent.Prerequisites) != 0 || independent.FollowUp != id {
		t.Fatal(blocked, independent)
	}
	typeText(&m, "R")
	check("Related requests", "Write help", "Add the preview")
	checkPanelSize(t, &m)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	check("Add the preview", "Start in Backlog · Original mail", "Original · Original mail")
	typeText(&m, "R")
	check("Related requests", "Original · Original mail")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	check("Original mail options", "2 related requests")
	press(&m, tea.KeyEsc)
	check("Project history", "Find> Original mail")
	press(&m, tea.KeyEsc)
	check("Preserve this draft")
}
