package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func checkPanelSize(t *testing.T, m *tui.Model) {
	t.Helper()
	for _, sz := range [][2]int{{1, 1}, {17, 3}, {22, 6}, {34, 10}, {50, 13}, {88, 24}, {155, 30}} {
		send(m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		lines := strings.Split(m.View(), "\n")
		if len(lines) > sz[1] {
			t.Fatalf("height %v: %s", sz, m.View())
		}
		for _, s := range lines {
			if ansi.StringWidth(s) > sz[0] {
				t.Fatalf("width %v: %s", sz, s)
			}
		}
	}
	send(m, tea.WindowSizeMsg{Width: 80, Height: 24})
}

func TestRecapPreservesDraftAndUnseenActivity(t *testing.T) {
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
	must(st.InsertParent(store.Parent{ID: "wait", TargetBranch: "main", Requester: "Grok Bot", Prompt: "שבועי Weekly email", Status: "merge_pending", CandidateCommit: "abc123"}))
	must(st.InsertParent(store.Parent{ID: "done", TargetBranch: "main", Prompt: "Help page", Status: "complete"}))
	m := tui.New(repo)
	check := func(want ...string) {
		t.Helper()
		for _, v := range want {
			if !strings.Contains(m.View(), v) {
				t.Fatalf("wanted %s in %s", v, m.View())
			}
		}
	}
	check("New /recap")
	typeText(&m, "Keep this draft")
	press(&m, tea.KeyTab)
	typeText(&m, "n")
	checkPanelSize(t, &m)
	check("Since I left", "All 2", "Decisions 1", "Finished 1", "Weekly email", "Grok Bot", "Merged locally")
	press(&m, tea.KeyTab)
	check("[Decisions 1]", "Weekly email")
	if strings.Contains(m.View(), "Help page") {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	check("Switch to All")
	press(&m, tea.KeyEnter)
	check("Weekly email", "m approve merge")
	press(&m, tea.KeyEsc)
	check("Needs me")
	press(&m, tea.KeyEsc)
	check("Since I left", "[Decisions 1]")
	press(&m, tea.KeyTab)
	check("[Finished 1]", "Help page")
	press(&m, tea.KeyEnter)
	check("Help page", "timeline")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyTab)
	must(st.InsertParent(store.Parent{ID: "later", TargetBranch: "other", Prompt: "New task", Status: "backlog"}))
	typeText(&m, "m")
	check("Marked seen", "New task", "All 1")
	if strings.Contains(m.View(), "Weekly email") {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	check("All caught up")
	typeText(&m, "i")
	check("Weekly email")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyTab)
	check("Keep this draft")
	if strings.Contains(m.View(), "New /recap") {
		t.Fatal(m.View())
	}
}

func TestRecapStaleDecisionRefreshes(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InsertParent(store.Parent{ID: "one", TargetBranch: "main", Prompt: "Settings", Status: "merge_pending", CandidateCommit: "abc123"}); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/recap")
	snap, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveMerge(snap.Inbox()[0]); err != nil {
		t.Fatal(err)
	}
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "That decision changed") || strings.Contains(m.View(), "m approve merge") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	submit(&m, "/recap")
	if !strings.Contains(m.View(), "Since I left") {
		t.Fatal(m.View())
	}
}
