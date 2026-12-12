package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestManageStartPauseCancelRestoreKeepsSelection(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/priority high")
	shows(t, &m, "high priority")
	typeText(&m, "Send the weekly digest")
	press(&m, tea.KeyCtrlS)
	typeText(&m, "Print all receipts")
	press(&m, tea.KeyCtrlS)
	submit(&m, "/board")
	shows(t, &m, "Backlog · 2", "> ◇ Print all receipts", "High · Saved for later", "z manage")
	press(&m, tea.KeyHome)
	typeText(&m, "z")
	shows(t, &m, "Manage request", "Start now", "Pause", "Set priority", "Change assistant", "Cancel request", "Send the weekly digest")
	checkPanelSize(t, &m)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Paused", "z manage or resume")
	typeText(&m, "s")
	work(t, repo)
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 || tasks[0].Status != "paused" || tasks[0].Priority != "high" || tasks[1].Priority != "normal" {
		t.Fatal(tasks)
	}
	press(&m, tea.KeyEnter)
	shows(t, &m, "Send the weekly digest", "high priority", "z manage or resume")
	typeText(&m, "z")
	shows(t, &m, "Resume")
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	checkPanelSize(t, &m)
	shows(t, &m, "Cancel this request?", "c confirm")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Cancel this request?")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Manage request")
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	typeText(&m, "c")
	shows(t, &m, "Send the weekly digest", "z restore", "cancelled")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Backlog · 1", "Print all receipts")
	if strings.Contains(m.View(), "Send the weekly digest") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyTab)
	submit(&m, "/manage")
	shows(t, &m, "Manage requests", "[Not started 1]", "Cancelled 1", "Print all receipts")
	checkPanelSize(t, &m)
	press(&m, tea.KeyTab)
	shows(t, &m, "[Cancelled 1]", "Send the weekly digest")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Restore to Backlog")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Restored to Backlog", "No cancelled")
	press(&m, tea.KeyTab)
	shows(t, &m, "[Not started 2]", "> Send the weekly digest")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Queued")
	press(&m, tea.KeyEsc)
	work(t, repo)
	tasks = state(t, repo).Tasks
	if tasks[0].Status == "backlog" || len(tasks[0].Phases) == 0 || tasks[1].Status != "backlog" {
		t.Fatal(tasks[0].Parent, tasks[1].Parent)
	}
}

func TestManageAssignmentPriorityAndRace(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Profiles = []config.Profile{{Name: "frontend", Harness: "claude", Work: []string{"true"}}}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	id, err := engine.SubmitRequest(repo, engine.Request{Prompt: "Edit preferences", Requester: "Grok Bot", Backlog: true, Mode: config.Vibing})
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/manage")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Requested by Grok Bot")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	checkPanelSize(t, &m)
	shows(t, &m, "Choose priority", "> Normal", "High", "Low")
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Priority changed to high")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Choose an assistant", "Design and frontend", "Let VibeQ assign")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Assistant choice saved", "Grok Bot → Claude")
	p := state(t, repo).Tasks[0]
	if p.Profile != "frontend" || p.Priority != "high" {
		t.Fatal(p.Parent)
	}
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Manage(p.Parent, store.QueueChange{Action: "priority", Value: "low"}); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "c")
	shows(t, &m, "changed or already started", "low priority")
	if p, err := st.GetParent(id); err != nil || p.Status != "backlog" || p.Priority != "low" {
		t.Fatal(p, err)
	}
	press(&m, tea.KeyEsc)
	typeText(&m, "I can type after closing")
	shows(t, &m, "I can type after closing")
}

func TestManagePausedPrerequisiteAndEmptyBoard(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/manage")
	shows(t, &m, "No requests waiting")
	press(&m, tea.KeyEsc)
	submit(&m, "First")
	press(&m, tea.KeyTab)
	typeText(&m, "z")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Paused")
	typeText(&m, "w")
	shows(t, &m, "Start after")
	press(&m, tea.KeyEsc)
	typeText(&m, "z")
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	typeText(&m, "c")
	shows(t, &m, "No tasks")
	typeText(&m, "b")
	shows(t, &m, "No tasks")
	press(&m, tea.KeyTab)
	submit(&m, "/manage")
	shows(t, &m, "[Cancelled 1]")
}
