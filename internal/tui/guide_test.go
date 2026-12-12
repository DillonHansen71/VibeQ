package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestHelpPreservesDraftAndPicksRealSettings(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "What about sending reminders?")
	press(&m, tea.KeyF1)
	shows(t, &m, "Help · Find an action", "Open the project board", "/inbox", "[All]", "Tab topics")
	checkPanelSize(t, &m)
	press(&m, tea.KeyTab)
	shows(t, &m, "[Delegate]", "Turn a list")
	typeText(&m, "choose who")
	shows(t, &m, "Choose who works", "/assign")
	press(&m, tea.KeyEnter)
	shows(t, &m, "project (current)", "auto")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	shows(t, &m, "What about sending reminders?", "auto")
	press(&m, tea.KeyF1)
	typeText(&m, "priority")
	press(&m, tea.KeyEnter)
	checkPanelSize(t, &m)
	shows(t, &m, "normal (current)", "high", "low")
	press(&m, tea.KeyHome)
	press(&m, tea.KeyEnter)
	shows(t, &m, "high priority", "What about sending reminders?")
	if n := len(state(t, repo).Tasks); n != 0 {
		t.Fatal(n)
	}
	press(&m, tea.KeyCtrlS)
	p := state(t, repo).Tasks[0]
	if p.Status != "backlog" || p.Priority != "high" || p.Assignee() != "Auto assign" || p.Prompt != "What about sending reminders?" {
		t.Fatal(p.Parent)
	}
}

func TestHelpEveryTopicScrollableAndOpensBoard(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/help")
	press(&m, tea.KeyEnd)
	shows(t, &m, "Retry a blocked step")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Select a card", "Read the failure")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	typeText(&m, "nonsense")
	shows(t, &m, "No matches")
	press(&m, tea.KeyCtrlU)
	typeText(&m, "Grok bot")
	shows(t, &m, "Connect Grok Bot", "/bots")
	press(&m, tea.KeyCtrlU)
	typeText(&m, "merge conflict")
	shows(t, &m, "/conflicts")
	press(&m, tea.KeyEnter)
	shows(t, &m, "ask (current)", "propose")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	submit(&m, "/help board")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Board", "No tasks")
	typeText(&m, "?")
	shows(t, &m, "Find an action")
	typeText(&m, "/quit")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Board")
}

func TestHelpDoesNotApproveOrSendInTask(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InsertParent(store.Parent{ID: "id", Status: "merge_pending", TargetBranch: "main", Prompt: "Save the date", CandidateCommit: "abc123"}); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "?")
	shows(t, &m, "Task shortcuts", "Read the quick review")
	typeText(&m, "approve")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Press e to request changes")
	typeText(&m, "m")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyCtrlU)
	typeText(&m, "quick review")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Quick review", "Save the date")
	if tsk, err := st.GetParent("id"); err != nil || tsk.MergeRequested {
		t.Fatal(tsk, err)
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	shown := m.View()
	if !strings.Contains(shown, "Needs me") || !strings.Contains(shown, "Save the date") {
		t.Fatal(shown)
	}
}
