package tui_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/engine"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestSubmitReopenAndRequestMerge(t *testing.T) {
	repo := initRepo(t)
	model := tui.New(repo)
	next, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	model = next.(tui.Model)
	for _, r := range "add a note from the tui" {
		next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		model = next.(tui.Model)
	}
	next, _ = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = next.(tui.Model)
	if err := engine.RunOnce(t.Context(), repo); err != nil {
		t.Fatal(err)
	}

	reopened := tui.New(repo)
	next, _ = reopened.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	reopened = next.(tui.Model)
	view := reopened.View()
	if !strings.Contains(view, "add a note from the tui") || !strings.Contains(view, "merge pending") {
		t.Fatalf("reopened view:\n%s", view)
	}

	next, _ = reopened.Update(tea.KeyMsg{Type: tea.KeyTab})
	reopened = next.(tui.Model)
	next, _ = reopened.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	reopened = next.(tui.Model)
	if !strings.Contains(reopened.View(), "merge requested") {
		t.Fatalf("after merge key:\n%s", reopened.View())
	}
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	snap, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tasks) != 1 || !snap.Tasks[0].MergeRequested {
		t.Fatalf("merge was not requested: %+v", snap.Tasks)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-m", "init")
	git("switch", "--detach")
	return dir
}
