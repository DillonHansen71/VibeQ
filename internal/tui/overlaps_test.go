package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestCompareSharedFilesWhileMergeFinishes(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Work = []string{"sh", "-ec", `printf '%s\n' "$VIBEQ_TASK_PROMPT" > ':(exclude)*'
echo 'other content' > other`}
	cfg.Commands.Plan = []string{"echo", "Update both files"}
	cfg.Commands.Acceptance = []string{"test", "-f", "other"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/overlaps")
	shows(t, &m, "No shared files")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	submit(&m, "Add weekly emails")
	submit(&m, "Save export format")
	work(t, repo)
	typeText(&m, "third draft")
	press(&m, tea.KeyF1)
	typeText(&m, "shared files")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Shared files · 2", "2 edits · :(exclude)*", "2 edits · other", "Add weekly emails", "Save export format")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEnter)
	shows(t, &m, "Compare", "1 of 2", "+Add weekly emails")
	checkPanelSize(t, &m)
	if strings.Contains(m.View(), "other content") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyTab)
	shows(t, &m, "2 of 2", "+Save export format")
	press(&m, tea.KeyEsc)
	typeText(&m, "i")
	shows(t, &m, "Merge queue", "Save export format", "o shared files")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Save export format")
	press(&m, tea.KeyEsc)
	typeText(&m, "o")
	typeText(&m, "d")
	shows(t, &m, "+Save export format")
	tasks := state(t, repo).Tasks
	for _, task := range tasks {
		if task.MergeRequested {
			t.Fatal("browsing a queue item approved it")
		}
	}
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.RequestMerge(tasks[1].ID); err != nil {
		t.Fatal(err)
	}
	work(t, repo)
	shows(t, &m, "+Save export format")
	press(&m, tea.KeyEsc)
	typeText(&m, "i")
	shows(t, &m, "isn’t in the merge queue")
	typeText(&m, "g")
	shows(t, &m, "No shared files", "1 pending")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	shows(t, &m, "third draft")
}
