package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestInboxFollowsOneDecisionAtATime(t *testing.T) {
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
	must(st.InsertParent(store.Parent{ID: "home", TargetBranch: "main", Prompt: "Original selection", Status: "queued"}))
	must(st.InsertParent(store.Parent{ID: "settings", TargetBranch: "release", Prompt: "Weekly email", Status: "running"}))
	must(st.SaveRouting("settings", "", "", []store.Subtask{{ID: "first", Key: "api"}, {ID: "second", Key: "ui"}, {ID: "third", Key: "docs"}}))
	for _, id := range []string{"first", "second"} {
		must(st.OpenSubtaskInput(id, "settings", "work", "work", "blocked", ""))
	}
	inputs, err := st.ListOpenInputs()
	must(err)
	for _, in := range inputs {
		must(st.Answer(in, store.Turn{Role: "assistant", Message: "Answer " + in.SubtaskID + "?", Proposal: "Fix " + in.SubtaskID, Action: "retry"}, false))
	}
	must(st.RecordPhaseSub("first", store.PhaseAttempt{ParentID: "settings", Phase: "acceptance", Status: "failed"}))
	must(st.RecordPhaseSub("third", store.PhaseAttempt{ParentID: "settings", Phase: "acceptance", Status: "passed"}))
	must(st.ReadyToMerge("settings", "third", false))
	m := tui.New(repo)
	typeText(&m, "Preserve this draft")
	press(&m, tea.KeyTab)
	typeText(&m, "i")
	check := func(want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(m.View(), w) {
				t.Fatalf("missing %q in\n%s", w, m.View())
			}
		}
	}
	check("Needs me · 1 of 3", "Answer first?", "Answer second?", "Merge · docs", "release")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	check("Answer second?", "Fix second", "a agree")
	typeText(&m, "m")
	if sub, err := st.GetSubtask("third"); err != nil || sub.MergeRequested {
		t.Fatalf("approval leaked to sibling: %+v, %v", sub, err)
	}
	typeText(&m, "a")
	check("Needs me · 2 of 2", "> Merge · docs")
	press(&m, tea.KeyEnter)
	check("Merge docs into release", "m approve merge", "Checks · 1 passed")
	if strings.Contains(m.View(), "Answer first?") {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	check("Needs me · 1 of 1", "Answer first?")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnter)
	submit(&m, "What do you recommend?")
	check("All caught up")
	press(&m, tea.KeyEsc)
	check("> ○ Original selection", "Preserve this draft")
	inputs, err = st.ListOpenInputs()
	must(err)
	if len(inputs) != 1 || inputs[0].SubtaskID != "first" || inputs[0].LastTurn().Role != "user" {
		t.Fatal(inputs)
	}
	sub, err := st.GetSubtask("third")
	must(err)
	if !sub.MergeRequested {
		t.Fatal("merge not requested")
	}
	m = tui.New(repo)
	submit(&m, "/inbox")
	check("All caught up")
	must(st.Answer(inputs[0], store.Turn{Role: "assistant", Message: "New question?"}, false))
	typeText(&m, "g")
	check("New question?")
	press(&m, tea.KeyEsc)
	check("Describe a change")
}

func TestInboxResizeAndConcurrentApproval(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"one", "two", "three", "four", "five"} {
		if err := st.InsertParent(store.Parent{ID: id, TargetBranch: "main", Prompt: id + " 界", Status: "merge_pending"}); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnd)
	for _, size := range [][2]int{{80, 24}, {33, 8}, {24, 6}, {48, 7}} {
		send(&m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View()
		if !strings.Contains(view, "five") || strings.Count(view, "\n")+1 > size[1] {
			t.Fatal(view)
		}
		for _, row := range strings.Split(view, "\n") {
			if ansi.StringWidth(row) > size[0] {
				t.Fatalf("wrapped %q", row)
			}
		}
	}
	press(&m, tea.KeyEnter)
	if err := st.SetCandidate("five", "changed"); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "m")
	for _, task := range state(t, repo).Tasks {
		if task.MergeRequested {
			t.Fatalf("stale merge of %s", task.ID)
		}
	}
	if !strings.Contains(m.View(), "> Merge") {
		t.Fatal(m.View())
	}
}

func TestMergeQueueShowsWhichStepsCanStartNext(t *testing.T) {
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
	must(st.InsertParent(store.Parent{ID: "settings", Prompt: "Weekly preferences", Status: "queued", TargetBranch: "release"}))
	must(st.SaveRouting("settings", "", "", []store.Subtask{{ID: "one", Key: "api"}, {ID: "two", Key: "screen", DependsOn: []string{"api"}}}))
	must(st.ReadyToMerge("settings", "one", false))
	m := tui.New(repo)
	send(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	submit(&m, "/queue")
	want := func(parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(m.View(), p) {
				t.Fatalf("missing %q in\n%s", p, m.View())
			}
		}
	}
	want("Merge queue · 1 of 2", "Approve merge", "After merge · 1 can continue · screen", "Waiting for api", "Tab Needs me")
	press(&m, tea.KeyTab)
	want("Needs me · 1 of 1", "Merge · api", "After merge", "Tab merge queue")
	press(&m, tea.KeyTab)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	want("Waiting for api", "Esc queue")
	typeText(&m, "m")
	if sub, err := st.GetSubtask("one"); err != nil || sub.MergeRequested {
		t.Fatalf("waiting row approved adjacent change: %+v %v", sub, err)
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	want("Merge api into release", "After merge · 1 can continue · screen", "m approve merge")
	typeText(&m, "m")
	want("Merge queue · 1 of 2", "1 · Queued", "Waiting for api")
	if sub, err := st.GetSubtask("one"); err != nil || !sub.MergeRequested {
		t.Fatalf("missing approval: %+v %v", sub, err)
	}
	for _, width := range []int{32, 41, 79, 84, 124} {
		send(&m, tea.WindowSizeMsg{Width: width, Height: 12})
		for _, line := range strings.Split(m.View(), "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("%d cells: %q", width, line)
			}
		}
	}
	press(&m, tea.KeyTab)
	want("All caught up")
	press(&m, tea.KeyEsc)
	submit(&m, "/queue")
	press(&m, tea.KeyEnter)
	if strings.Contains(m.View(), "approve merge") {
		t.Fatal(m.View())
	}
}

func TestQueueNeverReplacesAWatchedChangeWithALiveApproval(t *testing.T) {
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
	must(st.InsertParent(store.Parent{ID: "project", Prompt: "Daily emails", Status: "queued", TargetBranch: "main"}))
	must(st.SaveRouting("project", "", "", []store.Subtask{{ID: "pref", Key: "preference"}, {ID: "display", Key: "display", DependsOn: []string{"preference"}}}))
	m := tui.New(repo)
	submit(&m, "/queue")
	press(&m, tea.KeyEnd)
	if !strings.Contains(m.View(), "preference") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	must(st.ReadyToMerge("project", "pref", false))
	typeText(&m, "g")
	typeText(&m, "m")
	sub, err := st.GetSubtask("pref")
	must(err)
	if sub.MergeRequested {
		t.Fatal("approved a change that appeared while reading a waiting step")
	}
}
