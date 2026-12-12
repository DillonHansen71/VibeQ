package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestLimitsUseNamedAssistantsAcrossRolesAndKeepDraft(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Team = config.Team{
		"general":  {Assistant: "/home/private/codex"},
		"review":   {Assistant: "codex"},
		"frontend": {Assistant: "claude"},
	}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	typeText(&m, "Next week's newsletter")
	press(&m, tea.KeyF1)
	typeText(&m, "assistant limits")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Assistant limits", "Codex", "Claude Code", "No extra limit", "10 min per call")
	if strings.Count(m.View(), "Codex") != 1 || strings.Contains(m.View(), "/home/private") {
		t.Fatal(m.View())
	}
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Limits · Codex")
	press(&m, tea.KeyRight)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyLeft)
	shows(t, &m, "One at a time", "5 minutes", "Waiting time")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Saved", "One at a time", "5 min per call")
	press(&m, tea.KeyTab)
	shows(t, &m, "No assistant calls")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Next week's newsletter")
	want := config.AssistantLimit{Parallel: 1, Minutes: 5}
	if q, err := config.ReadQueue(repo); err != nil || len(q.AssistantLimits) != 1 || q.AssistantLimits["codex"] != want || q.ParallelTasks != 2 {
		t.Fatal(q, err)
	}
	m = tui.New(repo)
	submit(&m, "/limits")
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	typeText(&m, "r")
	shows(t, &m, "No extra limit", "10 minutes")
	press(&m, tea.KeyEsc)
	shows(t, &m, "5 min per call")
	press(&m, tea.KeyEnter)
	if err := config.SaveAssistantLimit(repo, "codex", want, config.AssistantLimit{Parallel: 3}); err != nil {
		t.Fatal(err)
	}
	press(&m, tea.KeyEnter)
	shows(t, &m, "changed in another window")
	press(&m, tea.KeyEsc)
	typeText(&m, "g")
	shows(t, &m, "Up to 3")
}

func TestActivityTabHoldsOpenTaskWhileItsCallFinishes(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i, id := range []string{"alpha", "bravo"} {
		if err := st.InsertParent(store.Parent{ID: id, Prompt: "Review " + id, Status: "running", TargetBranch: "main"}); err != nil {
			t.Fatal(err)
		}
		c := store.AssistantCall{Task: id, Name: "writer", Step: "review", QueuedAt: store.Now()}
		if i == 0 {
			c.StartedAt = store.Now()
			c.Minutes = 5
		}
		if err := st.RecordCall(c); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	submit(&m, "/limits")
	press(&m, tea.KeyTab)
	shows(t, &m, "1 running · 1 waiting", "Review alpha", "Review bravo", "Reviewing", "of 5m")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Review bravo", "Waiting for writer")
	if err := st.EndCall("bravo"); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "g")
	shows(t, &m, "Review bravo")
	press(&m, tea.KeyEsc)
	typeText(&m, "g")
	shows(t, &m, "1 running · 0 waiting", "Review alpha")
	if strings.Contains(m.View(), "Review bravo") {
		t.Fatal(m.View())
	}
}
