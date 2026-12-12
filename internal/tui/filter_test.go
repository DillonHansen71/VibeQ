package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestFilterRequesterBranchAndStateWhileWorkerFinishes(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, p := range []store.Parent{
		{ID: "a", Prompt: "Weekly report", Requester: "Grok Bot", Status: "queued", TargetBranch: "main", Profile: "Writer"},
		{ID: "b", Prompt: "Weekly export", Requester: "Grok Bot", Status: "complete", TargetBranch: "main", Profile: "Writer"},
		{ID: "c", Prompt: "Public home page", Requester: "Grok Bot", Status: "queued", TargetBranch: "staging", Profile: "Designer"},
		{ID: "d", Prompt: "Budget warning", Status: "merge_pending", TargetBranch: "release", CandidateCommit: "abc123"},
		{ID: "e", Prompt: "Fixed footer", Requester: "Grok Bot", Status: "queued", TargetBranch: "main", Profile: "Designer"},
	} {
		if err := st.InsertParent(p); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	submit(&m, "/board")
	typeText(&m, "f")
	checkPanelSize(t, &m)
	shows(t, &m, "Filter cards · 5 of 5", "[Show]", "All cards", "Open", "Needs me", "High priority", "Pull requests")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnd)
	shows(t, &m, "[Requester]", "Filter cards · 3 of 5", "Open · Grok Bot", "No requester name")
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnd)
	shows(t, &m, "[Assistant]", "Open · Grok Bot · Writer", "Filter cards · 1 of 5")
	press(&m, tea.KeyHome)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyDown)
	shows(t, &m, "[Branch]", "Open · Grok Bot · main", "Filter cards · 2 of 5")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Board · 2 of 5 · Filter", "Ready · 2", "Weekly report", "Fixed footer", "Esc clear")
	for _, hide := range []string{"Weekly export", "Public home page", "Budget warning"} {
		if strings.Contains(m.View(), hide) {
			t.Fatal(m.View())
		}
	}
	checkPanelSize(t, &m)
	typeText(&m, "i")
	shows(t, &m, "Needs me", "Budget warning")
	press(&m, tea.KeyEsc)
	typeText(&m, "b")
	shows(t, &m, "List · 2 of 5 · Filter", "Fixed footer")
	press(&m, tea.KeyHome)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Weekly report")
	if err := st.SetStatus("a", "complete"); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "g")
	shows(t, &m, "Weekly report", "complete")
	if strings.Contains(m.View(), "Fixed footer") {
		t.Fatal("detail switched to a different card")
	}
	press(&m, tea.KeyEsc)
	shows(t, &m, "1 of 5 · Filter", "Fixed footer")
	if err := st.SetStatus("e", "complete"); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "g")
	shows(t, &m, "No matching cards", "Esc clear")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Weekly export", "Public home page", "Budget warning")
}

func TestFilterTextBatchAndResetPreserveDraft(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var items []store.BatchEntry
	for _, name := range []string{"Browse weekly reports", "Print receipts"} {
		items = append(items, store.BatchEntry{Task: store.Parent{ID: store.NewID(), Prompt: name, Status: "backlog", TargetBranch: "main"}})
	}
	receipt, err := st.SubmitBatch(items, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertParent(store.Parent{ID: "third", Prompt: "Other receipt", Status: "queued", TargetBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/filter receipt")
	shows(t, &m, "Filter cards · 2 of 3")
	press(&m, tea.KeyShiftTab)
	press(&m, tea.KeyDown)
	shows(t, &m, "[Batch]", receipt.ID, "Browse weekly reports", "1 of 3")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Filter", "Print receipts")
	if strings.Contains(m.View(), "Other receipt") {
		t.Fatal(m.View())
	}
	typeText(&m, "f")
	press(&m, tea.KeyCtrlR)
	shows(t, &m, "3 of 3")
	press(&m, tea.KeyEsc)
	shows(t, &m, "1 of 3 · Filter")
	typeText(&m, "f")
	press(&m, tea.KeyCtrlR)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Other receipt", "Browse weekly reports", "Print receipts")
	press(&m, tea.KeyTab)
	typeText(&m, "Draft reminder")
	press(&m, tea.KeyF1)
	typeText(&m, "filter")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Filter cards")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Draft reminder")
}

func TestFilterMatchesDesignRoleBeforeWorkStarts(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Team = config.Team{"general": {Assistant: "codex"}, "frontend": {Assistant: "claude"}}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	typeText(&m, "Design: Add a discount field")
	press(&m, tea.KeyCtrlS)
	submit(&m, "/assign general")
	typeText(&m, "Design: Explicit override")
	press(&m, tea.KeyCtrlS)
	submit(&m, "/filter claude")
	shows(t, &m, "1 of 2")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Add a discount field")
	if strings.Contains(m.View(), "Explicit override") {
		t.Fatal(m.View())
	}
}

func TestFilterPhrasesAndIDs(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	entries := []store.BatchEntry{
		{Task: store.Parent{ID: "12349abcdef0", Prompt: "Review group 9 topic 1", Status: "backlog", TargetBranch: "main"}},
		{Task: store.Parent{ID: "12359abcdef0", Prompt: "Review group 4 topic 9", Status: "backlog", TargetBranch: "main"}},
	}
	receipt, err := st.SubmitBatch(entries, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertParent(store.Parent{ID: "9999abcdef01", Prompt: "Review group 4 topic 2", Status: "backlog", TargetBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	for _, example := range []struct{ query, count string }{
		{"group 9", "2 of 3"},
		{`review "GROUP 9"`, "1 of 3"},
		{`"topic 1 backlog"`, "0 of 3"},
		{"12349abcdef0", "1 of 3"},
		{receipt.ID, "2 of 3"},
	} {
		submit(&m, "/filter "+example.query)
		shows(t, &m, "Filter cards · "+example.count)
		press(&m, tea.KeyEsc)
	}
	submit(&m, `/filter "group 9"`)
	press(&m, tea.KeyEnter)
	shows(t, &m, "1 of 3 · Filter", "Review group 9 topic 1")
}
