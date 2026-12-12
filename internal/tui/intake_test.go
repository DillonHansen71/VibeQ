package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/tui"
)

func pasted(m *tui.Model, text string) {
	send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true})
}

func shows(t *testing.T, m *tui.Model, want ...string) {
	t.Helper()
	v := ansi.Strip(m.View())
	for _, needle := range want {
		if !strings.Contains(v, needle) {
			t.Fatalf("missing %q in\n%s", needle, v)
		}
	}
}

func TestBatchFromPasteToReview(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = true
	cfg.Commands.Plan = []string{"echo", "Save and display the preference."}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_TASK_PROMPT" in
      "Save schedule"*"Survives a reload"*) echo weekly > schedule;;
      "Display schedule") grep -q weekly schedule;echo weekly > display;;
      *) exit 3;;
    esac`}
	cfg.Commands.Review = []string{"test", "-f", "schedule"}
	cfg.Commands.Acceptance = []string{"grep", "-q", "weekly", "schedule"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	pasted(&m, "- Save schedule\n- Save  schedule\n- Display schedule")
	shows(t, &m, "New batch", "3 of 50")
	checkPanelSize(t, &m)
	press(&m, tea.KeyCtrlS)
	shows(t, &m, "Review batch", "2 of 3 selected", "Repeats left out", "Possible overlap with #3", "Review plans first")
	checkPanelSize(t, &m)
	typeText(&m, "g")
	shows(t, &m, "How will you tell")
	typeText(&m, "Survives a reload")
	press(&m, tea.KeyCtrlS)
	typeText(&m, "m")
	typeText(&m, "o")
	typeText(&m, "o")
	shows(t, &m, "Order possible overlaps", "Start after planning", "Survives a reload")
	press(&m, tea.KeyCtrlS)
	shows(t, &m, "Confirm batch", "2 cards", "1 card left out", "Save for later", "wait for #1 to merge", "Approve each local merge")
	checkPanelSize(t, &m)
	if len(state(t, repo).Tasks) != 0 {
		t.Fatal("submitted during preview")
	}
	press(&m, tea.KeyEnter)
	shows(t, &m, "Saved 2 cards", "2 saved", "Display schedule")
	checkPanelSize(t, &m)
	typeText(&m, "s")
	shows(t, &m, "Start the 2 saved")
	press(&m, tea.KeyEsc)
	work(t, repo)
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 {
		t.Fatal(tasks)
	}
	if tasks[0].Batch.Position == 2 {
		tasks[0], tasks[1] = tasks[1], tasks[0]
	}
	if tasks[0].Status != "backlog" || tasks[0].Batch.Success != "Survives a reload" || len(tasks[1].Prerequisites) != 1 || tasks[1].Prerequisites[0].ID != tasks[0].ID {
		t.Fatal(tasks[0].Batch, tasks[1].Prerequisites)
	}
	typeText(&m, "s")
	press(&m, tea.KeyEnter)
	work(t, repo)
	typeText(&m, "g")
	shows(t, &m, "1 decision", "0 saved")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Save schedule", "m request merge")
	typeText(&m, "v")
	shows(t, &m, "Requested result", "Survives a reload")
	press(&m, tea.KeyEsc)
	typeText(&m, "m")
	press(&m, tea.KeyEsc)
	work(t, repo)
	typeText(&m, "g")
	shows(t, &m, "1/2 done", "1 decision")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Display schedule", "m request merge")
	typeText(&m, "m")
	work(t, repo)
	m = tui.New(repo)
	submit(&m, "/batches")
	shows(t, &m, "Batches", "Save schedule + 1 more", "2/2 done")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Display schedule")
	press(&m, tea.KeyEsc)
	shows(t, &m, "2/2 done")
	press(&m, tea.KeyEsc)
	shows(t, &m, "Batches")
	if git(t, repo, "show", "main:display") != "weekly" {
		t.Fatal("dependent change not delivered")
	}
}

func TestBatchEditingAndReordering(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/batch")
	pasted(&m, "1. Print receipt\n2. Email receipt\n3. Save invoice")
	press(&m, tea.KeyCtrlS)
	typeText(&m, "?")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnd)
	shows(t, &m, "Enter again")
	press(&m, tea.KeyEsc)
	typeText(&m, "a")
	shows(t, &m, "Choose an assistant", "Suggest by description", "Let VibeQ assign")
	checkPanelSize(t, &m)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyDown)
	typeText(&m, "A")
	shows(t, &m, "Let VibeQ assign")
	press(&m, tea.KeyDown)
	typeText(&m, "g")
	typeText(&m, "Has date")
	press(&m, tea.KeyCtrlS)
	typeText(&m, "x")
	shows(t, &m, "2 of 2", "Combined", "Has date")
	typeText(&m, "u")
	shows(t, &m, "3 of 3", "Undid last card edit", "Has date")
	typeText(&m, "x")
	typeText(&m, "J")
	typeText(&m, "e")
	press(&m, tea.KeyCtrlE)
	typeText(&m, " daily")
	press(&m, tea.KeyCtrlS)
	typeText(&m, "o")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	shows(t, &m, "/batch to resume")
	submit(&m, "/batch")
	press(&m, tea.KeyCtrlS)
	shows(t, &m, "2 of 2 selected", "Run in order", "Has date", "Email receipt daily")
	press(&m, tea.KeyEnter)
	shows(t, &m, "#1  Save invoice", "#2  Print receipt", "Email receipt daily", "wait for #1 to merge")
	press(&m, tea.KeyEnter)
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 {
		t.Fatal(tasks)
	}
	for _, task := range tasks {
		if task.Batch == nil || !strings.Contains(task.ConfigSnapshot, `"assignment":"auto"`) {
			t.Fatal(task.Prompt, task.Batch, task.Assignee())
		}
		if task.Batch.Position == 2 && task.Prompt != "Print receipt\nEmail receipt daily\nSuccess looks like this\nHas date" {
			t.Fatal(task.Prompt)
		}
	}
}

func TestBatchKeepTogetherAndStaleConfirmation(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "Reduce startup time")
	press(&m, tea.KeyCtrlN)
	press(&m, tea.KeyEnter)
	typeText(&m, "Keep existing preferences")
	press(&m, tea.KeyTab)
	shows(t, &m, "Keep this text on one card")
	press(&m, tea.KeyCtrlS)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Confirm batch · 1 card")
	if _, err := engine.SubmitRequest(repo, engine.Request{Mode: config.Vibes, Prompt: "Reduce startup time\nKeep existing preferences", Backlog: true}); err != nil {
		t.Fatal(err)
	}
	press(&m, tea.KeyEnter)
	shows(t, &m, "changed", "Already open")
	if len(state(t, repo).Tasks) != 1 {
		t.Fatal("saved stale confirmation")
	}
	press(&m, tea.KeySpace)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Choose at least one")
	press(&m, tea.KeySpace)
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnter)
	if len(state(t, repo).Tasks) != 2 {
		t.Fatal(m.View())
	}
}
