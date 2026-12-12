package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestStartAfterKeepsADraftAndRequiresTheUpstreamToStart(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	want := func(terms ...string) {
		t.Helper()
		for _, term := range terms {
			if !strings.Contains(m.View(), term) {
				t.Fatalf("missing %q in\n%s", term, m.View())
			}
		}
	}
	submit(&m, "/after")
	want("Start after", "No matching requests yet")
	press(&m, tea.KeyEsc)
	typeText(&m, "Save the weekly setting")
	press(&m, tea.KeyCtrlS)
	want("Saved to Backlog")
	typeText(&m, "Show that setting on the screen")
	press(&m, tea.KeyCtrlO)
	want("Save the weekly setting", "Start this one first", "Space select")
	press(&m, tea.KeySpace)
	want("[✓] Save", "1 selected")
	for _, w := range []int{1, 16, 42, 53, 80, 110} {
		send(&m, tea.WindowSizeMsg{Width: w, Height: 11})
		lines := strings.Split(m.View(), "\n")
		if len(lines) > 11 {
			t.Fatal("height", w, lines)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > w {
				t.Fatalf("%d cells: %q", w, line)
			}
		}
	}
	press(&m, tea.KeyEnter)
	want("Show that setting on the screen", "After 1")
	press(&m, tea.KeyEnter)
	s := state(t, repo)
	if len(s.Tasks) != 2 || len(s.Tasks[1].Prerequisites) != 1 || s.Tasks[1].Prerequisites[0].ID != s.Tasks[0].ID {
		t.Fatal(s.Tasks)
	}
	work(t, repo)
	s = state(t, repo)
	if s.Tasks[0].Status != "backlog" || s.Tasks[1].Status != "queued" {
		t.Fatal(s.Tasks)
	}
	m = tui.New(repo)
	submit(&m, "/queue")
	want("Waiting for Save the weekly setting", "Saved for later")
	press(&m, tea.KeyEsc)
	submit(&m, "/after")
	want("No selection")
	press(&m, tea.KeyEsc)
}

func TestPickerRejectsStaleEditsAndExplainsCircularWait(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.InsertParent(store.Parent{ID: "a", Prompt: "Save first", Status: "backlog", TargetBranch: "main"}))
	_, err = st.SubmitParent(store.Parent{ID: "b", Prompt: "Display second", Status: "queued", TargetBranch: "main"}, "", "", "a")
	must(err)
	m := tui.New(repo)
	submit(&m, "/queue")
	if !strings.Contains(m.View(), "Saved for later") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyHome)
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "s start task") {
		t.Fatal(m.View())
	}
	typeText(&m, "w")
	press(&m, tea.KeySpace)
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "wait for each other") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	typeText(&m, "w")
	if !strings.Contains(m.View(), "[✓] Save first") {
		t.Fatal(m.View())
	}
	typeText(&m, "c")
	current, err := st.GetParent("b")
	must(err)
	must(st.SetPrerequisites(current, nil))
	chosen, ok, err := st.NextActionable(nil)
	must(err)
	if !ok || chosen.ID != "b" {
		t.Fatal(chosen)
	}
	started, err := st.StartWork(chosen)
	must(err)
	if !started {
		t.Fatal("not started")
	}
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "already started") {
		t.Fatal(m.View())
	}
}

func TestWaitForEarlierBatchAppliesOnlyToSelectedCard(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	pasted(&m, "- Save the weekly email schedule\n- Style the home page")
	press(&m, tea.KeyCtrlS)
	press(&m, tea.KeyCtrlS)
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEsc)
	task := state(t, repo).Tasks[0]
	typeText(&m, "Display the weekly email schedule")
	press(&m, tea.KeyCtrlO)
	shows(t, &m, "Similar wording", "No selection", "Save the weekly email schedule")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyCtrlN)
	press(&m, tea.KeyEnter)
	typeText(&m, "Write release notes")
	press(&m, tea.KeyCtrlS)
	shows(t, &m, "2 of 2 selected", "w · Similar request · Save the weekly email schedule")
	typeText(&m, "w")
	checkPanelSize(t, &m)
	shows(t, &m, "Start after · Card 1", "[ ] Save the weekly email schedule", "Similar wording")
	press(&m, tea.KeySpace)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Wait for 1 request", "Save the weekly email schedule")
	typeText(&m, "u")
	shows(t, &m, "Undid last card", "w · Similar")
	press(&m, tea.KeyCtrlO)
	press(&m, tea.KeySpace)
	press(&m, tea.KeyEnter)
	typeText(&m, "J")
	shows(t, &m, "w · Wait for 1 request")
	typeText(&m, "x")
	shows(t, &m, "1 of 1 selected", "w · Wait for 1 request")
	typeText(&m, "u")
	press(&m, tea.KeyCtrlS)
	shows(t, &m, "Confirm batch", "Wait for Save the weekly email schedule", "Write release notes")
	press(&m, tea.KeyEnter)
	tasks := state(t, repo).Tasks
	if len(tasks) != 4 || len(tasks[2].Prerequisites) != 0 || len(tasks[3].Prerequisites) != 1 || tasks[3].Prerequisites[0].ID != task.ID {
		t.Fatal(tasks)
	}
	if tasks[2].Prompt != "Write release notes" || tasks[3].Prompt != "Display the weekly email schedule" {
		t.Fatal(tasks)
	}
}
