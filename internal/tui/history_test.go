package tui_test

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestFindPastDecisionAndKeepDraft(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.InsertParent(store.Parent{ID: "task", TargetBranch: "old-branch", Prompt: "Notification choices", Requester: "Grok Bot", Status: "running"}))
	must(st.OpenInput(store.InputRequest{ParentID: "task", Summary: "Choose", Phase: "work", BlockedTransition: "work", Evidence: "private-log"}))
	open, err := st.ListOpenInputs()
	must(err)
	must(st.Answer(open[0], store.Turn{Role: "assistant", Message: "Use weekly messages?", Action: "retry", Proposal: "Keep the daily schedule."}, false))
	open, err = st.ListOpenInputs()
	must(err)
	must(st.AcceptDecision(open[0]))
	must(st.SetStatus("task", "complete"))
	m := tui.New(repo)
	typeText(&m, "Finish writing this draft")
	press(&m, tea.KeyCtrlF)
	typeText(&m, "DAILY")
	if view := m.View(); !strings.Contains(view, "Notification choices") || !strings.Contains(view, "Grok Bot") || !strings.Contains(view, "daily") || strings.Contains(view, "private-log") {
		t.Fatal(view)
	}
	press(&m, tea.KeyCtrlT)
	checkPanelSize(t, &m)
	if view := m.View(); !strings.Contains(view, "Discussion #") || !strings.Contains(view, "Keep the daily schedule.") || !strings.Contains(view, "Approved") || strings.Contains(view, "private-log") {
		t.Fatal(view)
	}
	press(&m, tea.KeyEsc)
	if !strings.Contains(m.View(), "DAILY") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	typeText(&m, "l")
	if !strings.Contains(m.View(), "Keep the daily schedule.") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	typeText(&m, "unrelated")
	if !strings.Contains(m.View(), "No matching tasks") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	if !strings.Contains(m.View(), "> Finish writing this draft") {
		t.Fatal(m.View())
	}
	m = tui.New(repo)
	submit(&m, "/history grok")
	if !strings.Contains(m.View(), "Notification choices") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	page, err := st.Transcripts(t.Context(), store.TranscriptQuery{Task: "task", Limit: 1})
	if err != nil || len(page) != 1 {
		t.Fatal(page, err)
	}
	submit(&m, fmt.Sprintf("/discussion #%d", page[0].Reference))
	if !strings.Contains(m.View(), "Keep the daily schedule.") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	submit(&m, "/discussion")
	if !strings.Contains(m.View(), "Decisions · Matches 1") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	typeText(&m, "t")
	for range 10 {
		if strings.Contains(m.View(), "Enter discussion") {
			break
		}
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "Discussion #") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	if !strings.Contains(m.View(), "Timeline · Highlights") {
		t.Fatal(m.View())
	}
}

func TestReviewShowsChecksAndOnlyTheSelectedChange(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Work = []string{"sh", "-ec", `printf 'new wording\n' > README.md; echo 'VIBEQ_SUMMARY=Updated heading.'`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SubmitRequest(repo, engine.Request{Prompt: "Refresh headline", Requester: "Grok Bot", Mode: config.Vibing}); err != nil {
		t.Fatal(err)
	}
	work(t, repo)
	m := tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	for _, want := range []string{"Grok Bot", "Checks · 2 placeholders", "d changes", "Updated heading."} {
		if !strings.Contains(m.View(), want) {
			t.Fatal(m.View())
		}
	}
	typeText(&m, "d")
	if view := m.View(); !strings.Contains(view, "+new wording") || !strings.Contains(view, "-readme") {
		t.Fatal(view)
	}
	typeText(&m, "m")
	if state(t, repo).Tasks[0].MergeRequested {
		t.Fatal("approved from preview")
	}
	press(&m, tea.KeyEsc)
	typeText(&m, "m")
	work(t, repo)
	m = tui.New(repo)
	submit(&m, "/history updated heading")
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "Checks · 3 placeholders") {
		t.Fatal(m.View())
	}
	typeText(&m, "d")
	if !strings.Contains(m.View(), "+new wording") {
		t.Fatal(m.View())
	}
}

func TestMultipleReviewLinksAreLocal(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "Weekly settings")
	press(&m, tea.KeyCtrlS)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	submit(&m, "https://example.org/project/pull/1?tracking=private")
	if !strings.Contains(m.View(), "pull/1") || strings.Contains(m.View(), "private") {
		t.Fatal(m.View())
	}
	typeText(&m, "p")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	submit(&m, "https://example.org/project/pull/2")
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	task := state(t, repo).Tasks[0]
	if task.Status != "backlog" || len(task.Reviews) != 2 || task.Reviews[0].State != "changes" || task.Reviews[1].State != "open" {
		t.Fatal(task.Reviews)
	}
	m = tui.New(repo)
	submit(&m, "/prs")
	if v := m.View(); !strings.Contains(v, "2 links") || !strings.Contains(v, "pull/2") || !strings.Contains(v, "pull/1") {
		t.Fatal(v)
	}
	// Two links can share a parent. Refresh and edit the selected one.
	press(&m, tea.KeyDown)
	press(&m, tea.KeyCtrlR)
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	if !strings.Contains(m.View(), "> open · https://example.org/project/pull/1") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	typeText(&m, "changes")
	if strings.Contains(m.View(), "pull/1") {
		t.Fatal(m.View())
	}
}

func TestHistoryFiltersFilesAndLongPaths(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Acceptance = []string{"grep", "-q", "weekly", "documentation/design/experience/communication/preferences/internationalization/weekly inbox.txt"}
	cfg.Commands.Work = []string{"sh", "-ec", `mkdir -p documentation/design/experience/communication/preferences/internationalization
echo weekly > "documentation/design/experience/communication/preferences/internationalization/weekly inbox.txt"`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SubmitRequest(repo, engine.Request{Prompt: "Improve notification controls", Branch: "main", Mode: config.Vibing, Requester: "Grok Bot"}); err != nil {
		t.Fatal(err)
	}
	work(t, repo)
	m := tui.New(repo)
	check := func(want ...string) {
		t.Helper()
		for _, word := range want {
			if !strings.Contains(m.View(), word) {
				t.Fatalf("missing %q in %s", word, m.View())
			}
		}
	}
	submit(&m, "/history weekly")
	check("Improve notification", "weekly inbox", "Grok Bot", "All · Matches 1")
	press(&m, tea.KeyTab)
	check("Files · Matches 1", "weekly inbox")
	press(&m, tea.KeyEnter)
	check("Improve notification controls")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyTab)
	check("Decisions", "No matching tasks")
	press(&m, tea.KeyCtrlU)
	press(&m, tea.KeyTab)
	typeText(&m, "Grok")
	check("People · Matches 1", "Grok Bot")
	press(&m, tea.KeyCtrlU)
	press(&m, tea.KeyTab)
	typeText(&m, "passed")
	check("Checks · Matches 1", "passed")
	press(&m, tea.KeyCtrlU)
	press(&m, tea.KeyTab)
	check("Branches")
	press(&m, tea.KeyTab)
	check("Dates")
	press(&m, tea.KeyTab)
	check("Pull requests", "No matching tasks")
	press(&m, tea.KeyTab)
	check("All · Matches 1")
	press(&m, tea.KeyShiftTab)
	check("Pull requests")
}
