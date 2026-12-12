package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/tui"
)

func TestQuickReviewKeepsTheDecisionAndShowsOnlyReportedResults(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Work = []string{"sh", "-ec", `echo 'new wording' > README.md
echo PRIVATE_TOOL_LOG
echo 'VIBEQ_SUMMARY=Updated the heading.'
echo 'VIBEQ_NOTE=Check the small screen layout.'
echo 'VIBEQ_TRY=Open the home page and look for the new heading.'`}
	cfg.Commands.Review = []string{"grep", "-q", "new wording", "README.md"}
	cfg.Commands.Acceptance = []string{"sh", "-c", config.FormattingCheck}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SubmitRequest(repo, engine.Request{Prompt: "Refresh headline", Mode: config.Vibing}); err != nil {
		t.Fatal(err)
	}
	work(t, repo)
	m := tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "v")
	check := func(want ...string) {
		t.Helper()
		view := m.View()
		for _, s := range want {
			if !strings.Contains(view, s) {
				t.Fatalf("missing %q in\n%s", s, view)
			}
		}
	}
	check("Quick review", "What changed", "Updated the heading.", "Review of the change", "formatting only", "No project test", "Check the small screen", "Try it", "Open the home page", "Your next decision")
	if strings.Contains(m.View(), "PRIVATE_TOOL_LOG") {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	if state(t, repo).Tasks[0].MergeRequested {
		t.Fatal("accidental approval from a summary")
	}
	typeText(&m, "d")
	check("+new wording")
	press(&m, tea.KeyEsc)
	check("Quick review")
	checkPanelSize(t, &m)
	send(&m, tea.WindowSizeMsg{Width: 44, Height: 10})
	press(&m, tea.KeyEnd)
	check("Your next decision")
	press(&m, tea.KeyHome)
	check("What changed")
	press(&m, tea.KeyEsc)
	send(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	check("m approve merge", "v review")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	submit(&m, "/history small screen")
	check("Matches 1", "Check the small screen")
}

func TestQuickReviewRequestEditsOnTheSameCard(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Work = []string{"sh", "-ec", "echo weekly > schedule"}
	cfg.Commands.Rework = []string{"sh", "-ec", `test "$VIBEQ_REVISION" = "Keep daily"
echo daily >> schedule
echo 'VIBEQ_SUMMARY=Both schedules are available.'`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Offer weekly delivery")
	work(t, repo)
	m = tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "v")
	if !strings.Contains(m.View(), "e request changes") {
		t.Fatal(m.View())
	}
	typeText(&m, "e")
	if !strings.Contains(m.View(), "What should change") || !strings.Contains(m.View(), "Enter request changes") {
		t.Fatal(m.View())
	}
	typeText(&m, "Cancel this")
	press(&m, tea.KeyEsc)
	if len(state(t, repo).Inbox()) != 1 {
		t.Fatal("submitted on escape")
	}
	typeText(&m, "e")
	typeText(&m, "Keep daily")
	press(&m, tea.KeyEnter)
	if len(state(t, repo).Inbox()) != 0 || !state(t, repo).Tasks[0].Revising {
		t.Fatal(m.View())
	}
	work(t, repo)
	m = tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "Revised after feedback.") || !strings.Contains(m.View(), "Both schedules are available.") || len(state(t, repo).Tasks) != 1 {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	work(t, repo)
	if got := git(t, repo, "show", "main:schedule"); got != "weekly\ndaily" {
		t.Fatal(got)
	}
}
