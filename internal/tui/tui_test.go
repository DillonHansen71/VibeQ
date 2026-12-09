package tui_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/paths"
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

	git(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "README.md")
	git(t, dir, "commit", "-m", "init")
	git(t, dir, "switch", "--detach")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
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
	return strings.TrimSpace(string(out))
}

func send(m *tui.Model, msg tea.Msg) {
	next, _ := m.Update(msg)
	*m = next.(tui.Model)
}

func press(m *tui.Model, key tea.KeyType) {
	send(m, tea.KeyMsg{Type: key})
}

func typeText(m *tui.Model, text string) {
	send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
}

func submit(m *tui.Model, text string) {
	typeText(m, text)
	press(m, tea.KeyEnter)
}

func work(t *testing.T, repo string) {
	t.Helper()
	if err := engine.RunOnce(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
}

func state(t *testing.T, repo string) store.Snapshot {
	t.Helper()
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	snap, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestAttachedTargetWarnsThenLandsAfterSwitch(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	git(t, repo, "branch", "feature")
	tip := git(t, repo, "rev-parse", "main")
	m := tui.New(repo)
	if !strings.Contains(m.View(), "switch away before merging") {
		t.Fatalf("missing initial checkout hint:\n%s", m.View())
	}
	submit(&m, "/branch feature")
	if strings.Contains(m.View(), "switch away before merging") {
		t.Fatal("checkout hint stayed on an available branch")
	}
	submit(&m, "/branch main")
	submit(&m, "attached task")
	work(t, repo)
	press(&m, tea.KeyTab)
	typeText(&m, "g")
	typeText(&m, "m")
	work(t, repo)
	if !state(t, repo).Tasks[0].NeedsInput || git(t, repo, "rev-parse", "main") != tip {
		t.Fatal("worker did not preserve the attached branch")
	}
	git(t, repo, "switch", "--detach")
	typeText(&m, "g")
	if strings.Contains(m.View(), "switch away before merging") {
		t.Fatal("checkout hint stayed after detach")
	}
	typeText(&m, "r")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "complete" || git(t, repo, "rev-parse", "main") != task.LandingCommit {
		t.Fatalf("retry did not land: %+v", task.Parent)
	}
}

func TestDraftAndNextCheckSurviveFailureAndClearOnSuccess(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/check false")
	cfgPath := paths.Config(repo)
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("{"), 0644); err != nil {
		t.Fatal(err)
	}
	submit(&m, "keep this draft")
	if !strings.Contains(m.View(), "> keep this draft") || !strings.Contains(m.View(), "check: false") {
		t.Fatalf("draft or override lost on error:\n%s", m.View())
	}
	if err := os.WriteFile(cfgPath, cfg, 0644); err != nil {
		t.Fatal(err)
	}
	press(&m, tea.KeyEnter)
	if strings.Contains(m.View(), "> keep this draft") || !strings.Contains(m.View(), "check: config") {
		t.Fatalf("draft or override survived success:\n%s", m.View())
	}
	submit(&m, "use configured check")
	work(t, repo)
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 || tasks[0].Prompt != "keep this draft" || !tasks[0].NeedsInput || tasks[1].Status != "merge_pending" {
		t.Fatalf("unexpected task acceptance results: %+v", tasks)
	}
}

func TestApproveSelectedChildrenFromDetail(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Commands.Route = []string{"echo", `{"deliverables":[{"key":"api","prompt":"api"},{"key":"ui","prompt":"ui"}]}`}
	cfg.Commands.Work = []string{"sh", "-ec", `
echo first > "$VIBEQ_PROMPT-first"
git add "$VIBEQ_PROMPT-first"
git -c user.name=test -c user.email=test@local commit -m first
echo second > "$VIBEQ_PROMPT-second"`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/check test -f api-first && test -f ui-first")
	submit(&m, "combine UI and API")
	work(t, repo)
	press(&m, tea.KeyTab)
	typeText(&m, "g")
	press(&m, tea.KeyEnter)
	// Cycle through both ready children and choose the one named in the footer.
	initial := m.View()
	press(&m, tea.KeyTab)
	second := m.View()
	if !(strings.Contains(initial, "m merge api") && strings.Contains(second, "m merge ui") ||
		strings.Contains(initial, "m merge ui") && strings.Contains(second, "m merge api")) {
		t.Fatalf("ready child selection did not change:\n%s\n%s", initial, second)
	}
	typeText(&m, "m")
	for _, sub := range state(t, repo).Tasks[0].Subtasks {
		if sub.MergeRequested != strings.Contains(second, "m merge "+sub.Key+" ·") {
			t.Fatalf("merge request did not match visible selection: %+v", sub)
		}
	}
	work(t, repo)
	press(&m, tea.KeyEsc)
	typeText(&m, "g")
	typeText(&m, "m") // List shortcut opens the parent's ready child for explicit approval.
	if !strings.Contains(m.View(), "m merge ") {
		t.Fatalf("remaining child is unavailable:\n%s", m.View())
	}
	typeText(&m, "m")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "complete" || git(t, repo, "rev-parse", "main") != task.LandingCommit {
		t.Fatalf("parent did not complete: %+v", task)
	}
	for _, path := range []string{"api-first", "api-second", "ui-first", "ui-second"} {
		git(t, repo, "show", "main:"+path)
	}
}

func TestListViewportKeepsActionTargetVisible(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 20; i++ {
		label := fmt.Sprintf("task-%02d", i)
		branch := "main"
		if i >= 10 {
			branch = "other"
		}
		if err := st.InsertParent(store.Parent{ID: label, Prompt: label, Status: "merge_pending", TargetBranch: branch}); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	press(&m, tea.KeyTab)
	for i := 0; i < 20; i++ {
		height := 9
		if i >= 12 {
			height = 6
		}
		send(&m, tea.WindowSizeMsg{Width: 48, Height: height})
		view := m.View()
		if lines := strings.Count(view, "\n") + 1; lines > height || !strings.Contains(view, fmt.Sprintf("> ● task-%02d", i)) {
			t.Fatalf("selected row %d outside %d-line viewport:\n%s", i, height, view)
		}
		if i < 19 {
			press(&m, tea.KeyDown)
		}
	}
	press(&m, tea.KeyUp)
	typeText(&m, "m")
	for _, task := range state(t, repo).Tasks {
		if task.MergeRequested != (task.ID == "task-18") {
			t.Fatalf("wrong merge target: %+v", task.Parent)
		}
	}
}

func TestReviseAndApprovePlanFromDetail(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/mode vibes")
	submit(&m, "add note")
	work(t, repo)
	m = tui.New(repo)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "a approve plan") {
		t.Fatal(m.View())
	}
	typeText(&m, "e")
	submit(&m, "also include examples")
	work(t, repo)
	m = tui.New(repo)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "also include examples") {
		t.Fatal(m.View())
	}
	typeText(&m, "a")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "merge_pending" || task.MergeRequested {
		t.Fatalf("unexpected state: %+v", task.Parent)
	}
	if v := git(t, repo, "show", task.CandidateCommit+":.vibeq-change.md"); !strings.Contains(v, "also include examples") {
		t.Fatal(v)
	}
}

func TestDetachAndRetryFromDetail(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	m := tui.New(repo)
	submit(&m, "a change")
	work(t, repo)
	press(&m, tea.KeyTab)
	typeText(&m, "g")
	typeText(&m, "m")
	work(t, repo)
	typeText(&m, "g")
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "d detach and retry") {
		t.Fatal(m.View())
	}
	typeText(&m, "d")
	typeText(&m, "n")
	if git(t, repo, "branch", "--show-current") != "main" {
		t.Fatal("cancel detached HEAD")
	}
	typeText(&m, "d")
	path := filepath.Join(repo, "local.txt")
	if err := os.WriteFile(path, []byte("local edits"), 0644); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "y")
	if git(t, repo, "branch", "--show-current") != "main" || !state(t, repo).Tasks[0].NeedsInput {
		t.Fatal("dirty checkout detached or retried")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	typeText(&m, "d")
	typeText(&m, "y")
	work(t, repo)
	if git(t, repo, "branch", "--show-current") != "" || state(t, repo).Tasks[0].Status != "complete" {
		t.Fatal("confirmed checkout did not land")
	}
}

func TestSlashModePicker(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "/")
	if !strings.Contains(m.View(), "/mode  Choose a submission mode") || !strings.Contains(m.View(), "/branch") {
		t.Fatalf("missing command suggestions:\n%s", m.View())
	}
	typeText(&m, "mo")
	press(&m, tea.KeyTab)
	if !strings.Contains(m.View(), "> vibing (current)") || !strings.Contains(m.View(), "vibe-max") {
		t.Fatalf("mode picker did not open:\n%s", m.View())
	}
	press(&m, tea.KeyDown)
	press(&m, tea.KeyTab)
	if !strings.Contains(m.View(), "> /mode vibe-max") {
		t.Fatalf("Tab did not fill the prompt:\n%s", m.View())
	}
	press(&m, tea.KeyEsc)
	submit(&m, "first")
	// Enter opens the picker for the full command. Typing filters its values.
	submit(&m, "/mode")
	typeText(&m, "vibe-m")
	if !strings.Contains(m.View(), "> vibe-max") || strings.Contains(m.View(), "(current)") {
		t.Fatalf("mode filter did not narrow the choices:\n%s", m.View())
	}
	press(&m, tea.KeyEnter)
	submit(&m, "second")
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 || tasks[0].Mode != config.Vibing || tasks[1].Mode != config.VibeMax {
		t.Fatalf("cancel and confirm submitted the wrong modes: %+v", tasks)
	}
}

func TestSlashBranchPickerAndCheckArgument(t *testing.T) {
	repo := initRepo(t)
	for i := 0; i < 8; i++ {
		git(t, repo, "branch", fmt.Sprintf("feature-%d", i))
	}
	m := tui.New(repo)
	send(&m, tea.WindowSizeMsg{Width: 60, Height: 8})
	typeText(&m, "/br")
	press(&m, tea.KeyEnter)
	typeText(&m, "feat")
	press(&m, tea.KeyUp)
	if view := m.View(); !strings.Contains(view, "> feature-7") || strings.Count(view, "\n")+1 > 8 {
		t.Fatalf("selected branch outside viewport:\n%s", view)
	}
	press(&m, tea.KeyEnter)
	typeText(&m, "/ch")
	press(&m, tea.KeyTab)
	submit(&m, "test -s README.md")
	submit(&m, "branch task")
	task := state(t, repo).Tasks[0]
	if task.TargetBranch != "feature-7" || task.SubmittedCheck == nil || *task.SubmittedCheck != "test -s README.md" {
		t.Fatalf("wrong branch or free-form check: %+v", task.Parent)
	}
}
