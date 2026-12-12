package tui_test

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestBoardSaveForLaterAndStart(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/check test -e .vibeq-change.md")
	typeText(&m, "Improve mobile settings")
	press(&m, tea.KeyCtrlS)
	if !strings.Contains(m.View(), "Saved to Backlog") {
		t.Fatal(m.View())
	}
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "backlog" || len(task.Phases) > 0 || task.SubmittedCheck == nil || *task.SubmittedCheck == "" {
		t.Fatal(task.Parent)
	}
	git(t, repo, "switch", "main")
	git(t, repo, "commit", "--allow-empty", "-m", "unrelated")
	tip := git(t, repo, "rev-parse", "main")
	m = tui.New(repo)
	submit(&m, "/board")
	if !strings.Contains(m.View(), "Backlog · 1") || !strings.Contains(m.View(), "> ◇ Improve mobile") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "s start task") {
		t.Fatal(m.View())
	}
	typeText(&m, "s")
	if !strings.Contains(m.View(), "queued") {
		t.Fatal(m.View())
	}
	work(t, repo)
	got := state(t, repo).Tasks[0]
	if got.ID != task.ID || got.BaseCommit != tip || got.Status != "merge_pending" {
		t.Fatal(got.Parent)
	}
	press(&m, tea.KeyEsc)
	typeText(&m, "g")
	if !strings.Contains(m.View(), "Review · 1") || !strings.Contains(m.View(), "Approve merge") {
		t.Fatal(m.View())
	}
	typeText(&m, "i")
	press(&m, tea.KeyEnter)
	typeText(&m, "m")
	work(t, repo)
	press(&m, tea.KeyEsc)
	typeText(&m, "g")
	if !strings.Contains(m.View(), "Done · 1") || !strings.Contains(m.View(), "Merged locally") {
		t.Fatal(m.View())
	}
}

func TestBoardNavigationResizeAndRefresh(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 15; i++ {
		status := "running"
		switch i {
		case 0:
			status = "backlog"
		case 1:
			status = "queued"
		case 13:
			status = "merge_pending"
		case 14:
			status = "complete"
		}
		id := fmt.Sprintf("card%02d", i)
		if err := st.InsertParent(store.Parent{ID: id, Prompt: id + " 漢字 and a long description", Status: status, TargetBranch: "design"}); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	send(&m, tea.WindowSizeMsg{Width: 120, Height: 20})
	submit(&m, "/board")
	press(&m, tea.KeyHome)
	for _, word := range []string{"Backlog 1", "Ready 1", "Working 11", "Review 1", "Done 1", "> card00"} {
		if !strings.Contains(m.View(), word) {
			t.Fatalf("missing %s\n%s", word, m.View())
		}
	}
	press(&m, tea.KeyRight)
	press(&m, tea.KeyRight)
	for i := 0; i < 10; i++ {
		press(&m, tea.KeyDown)
	}
	for _, size := range [][2]int{{120, 16}, {100, 10}, {80, 24}, {39, 7}, {100, 24}} {
		send(&m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		if !(strings.Contains(view, "> card12") || strings.Contains(view, "> ● card12")) || strings.Count(view, "\n")+1 > size[1] {
			t.Fatal(view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("wrapped %q", line)
			}
		}
	}
	press(&m, tea.KeyRight)
	if !strings.Contains(m.View(), "> card13") {
		t.Fatal(m.View())
	}
	if err := st.SetStatus("card13", "complete"); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "g")
	if !strings.Contains(m.View(), "> card13") || !strings.Contains(m.View(), "Done 2") {
		t.Fatal(m.View())
	}
	typeText(&m, "b")
	if !strings.Contains(m.View(), "> ✓ card13") {
		t.Fatal(m.View())
	}
}

func TestOneTimeAssignmentAndPlanning(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-ec", `
case "$VIBEQ_PLAN_KIND" in
 assignment)
   grep -q 'Design and frontend' || exit 1
   echo '{"deliverables":[{"key":"api","profile":"default","prompt":"Save preferences"},{"key":"ui","profile":"frontend","prompt":"Design settings","depends_on":["api"]}]}';;
 *) echo "Plan the change." ;;
esac`}
	cfg.Commands.Work = []string{"sh", "-ec", `if test -n "$VIBEQ_PARENT_ID"; then echo saved > settings; else echo general > separate; fi`}
	cfg.Profiles = []config.Profile{{Name: "frontend", Description: "Design and frontend", Harness: "command", Work: []string{"sh", "-ec", `if test -n "$VIBEQ_PARENT_ID"; then test -s settings; echo mobile > ui; else echo layout > extra; fi`}}}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/assign")
	if v := m.View(); !strings.Contains(v, "Let VibeQ assign") || !strings.Contains(v, "Design and frontend") {
		t.Fatal(v)
	}
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	submit(&m, "Save and display preferences")
	submit(&m, "Keep the default")
	work(t, repo)
	first := state(t, repo).Tasks
	if len(first) != 2 || len(first[0].Subtasks) != 2 || first[0].Status != "complete" || len(first[0].Dependencies) != 1 || len(first[1].Subtasks) != 0 {
		t.Fatalf("routing: %+v", first)
	}
	parts := first[0].Assignments()
	if len(parts) != 2 || parts[1].Key != "ui" || len(parts[1].DependsOn) != 1 || parts[1].DependsOn[0] != "api" || parts[1].Deliverable != "Design settings" || parts[1].Assignee != "frontend" {
		t.Fatal(parts)
	}
	if git(t, repo, "show", "main:ui") != "mobile" {
		t.Fatal("frontend work missing")
	}
	submit(&m, "/assign frontend")
	submit(&m, "Another layout")
	work(t, repo)
	if got := state(t, repo).Tasks[2]; got.Profile != "frontend" || got.Status != "complete" || git(t, repo, "show", "main:extra") != "layout" {
		t.Fatal(got.Profile, got.Status)
	}
}

func TestTimelinePaginatesWithoutLosingPlace(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "Plan the next release")
	press(&m, tea.KeyCtrlS)
	id := state(t, repo).Tasks[0].ID
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(i int) {
		t.Helper()
		p, err := st.BeginPhase(id, fmt.Sprintf("review-%03d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		status := "passed"
		if i == 53 {
			status = "failed"
		}
		if err := st.FinishPhase(p, status, "", "sensitive notes", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 56; i++ {
		add(i)
	}
	m = tui.New(repo)
	submit(&m, "/board")
	press(&m, tea.KeyEnter)
	typeText(&m, "t")
	check := func(want string) {
		t.Helper()
		if !strings.Contains(m.View(), want) || strings.Contains(m.View(), "sensitive notes") {
			t.Fatalf("want %q in\n%s", want, m.View())
		}
	}
	check("Timeline · Highlights")
	check("review-053 · failed")
	check("Request · backlog")
	press(&m, tea.KeyTab)
	check("All steps")
	check("review-056 · passed")
	press(&m, tea.KeyEnd)
	check("100/113")
	press(&m, tea.KeyEnd)
	check("113/113")
	add(57)
	check("113/113")
	typeText(&m, "g")
	check("review-057")
	for _, size := range [][2]int{{32, 10}, {50, 14}, {80, 22}, {100, 32}} {
		send(&m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View()
		if strings.Count(v, "\n") >= size[1] {
			t.Fatalf("too tall for %v: %s", size, v)
		}
		for _, line := range strings.Split(v, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("too wide for %v: %s", size, line)
			}
		}
	}
	press(&m, tea.KeyEsc)
	check("Plan the next release")
}

func TestBoardIdentifiesWhoAskedAndWhoWorks(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InsertParent(store.Parent{ID: "saved", Requester: "Grok Bot", Status: "backlog", Prompt: "Save weekly settings", Profile: "design", TargetBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/board")
	for _, w := range []int{80, 118, 164} {
		send(&m, tea.WindowSizeMsg{Width: w, Height: 24})
		view := m.View()
		lines := strings.Split(view, "\n")
		body := strings.Join(lines[:len(lines)-3], "\n")
		for _, want := range []string{"Grok Bot", "main", "Saved for later", "Save weekly"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%d missing %s: %s", w, want, view)
			}
		}
	}
}

func TestCompactBoardShowsDistinctNumberedCards(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, number := range []string{"49", "50"} {
		if err := st.InsertParent(store.Parent{ID: "card" + number, Prompt: "Review group 9 topic " + number,
			Requester: "Grok Bot", Status: "backlog", TargetBranch: "main"}); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	send(&m, tea.WindowSizeMsg{Width: 72, Height: 15})
	submit(&m, "/board")
	typeText(&m, "f")
	typeText(&m, `"group 9"`)
	press(&m, tea.KeyEnter)
	shows(t, &m, `Filter · "group 9"`, "Review group 9 topic 49 Grok Bot → General", "Review group 9 topic 50 Grok Bot → General", "Saved for later")
	checkPanelSize(t, &m)
	send(&m, tea.WindowSizeMsg{Width: 39, Height: 10})
	shows(t, &m, "Review group 9 topic 49", "Review group 9 topic 50", "Saved")
	checkPanelSize(t, &m)
}
