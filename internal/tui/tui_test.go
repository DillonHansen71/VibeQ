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
	work(t, repo)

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
	// Exercise the native planner command line without a model account.
	bin, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()

	git(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "README.md")
	git(t, dir, "commit", "-m", "init")
	git(t, dir, "switch", "--detach")
	cfg := config.Default()
	cfg.AutoMerge = false
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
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

func TestValidatedTaskAutoLandsInAttachedCheckout(t *testing.T) {
	repo := initRepo(t)
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "switch", "main")
	m := tui.New(repo)
	submit(&m, "attached task")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "complete" || git(t, repo, "branch", "--show-current") != "main" || git(t, repo, "rev-parse", "HEAD") != task.LandingCommit || git(t, repo, "status", "--porcelain") != "" {
		t.Fatalf("attached target did not advance cleanly: %+v", task)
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
	if strings.Contains(m.View(), "> keep this draft") || strings.Contains(m.View(), "check: false") {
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
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.Commands.Route = []string{"echo", `{"deliverables":[{"key":"api","prompt":"api"},{"key":"ui","prompt":"ui"}]}`}
	cfg.Commands.Work = []string{"sh", "-ec", `
echo first > "$VIBEQ_TASK_PROMPT-first"
git add "$VIBEQ_TASK_PROMPT-first"
git -c user.name=test -c user.email=test@local commit -m first
echo second > "$VIBEQ_TASK_PROMPT-second"`}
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

func TestExistingCheckoutRequestResumesAutomatically(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	m := tui.New(repo)
	submit(&m, "a change")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.OpenInput(store.InputRequest{ParentID: task.ID, Phase: "merge", BlockedTransition: "merge", Summary: "target branch main is checked out at " + repo, Evidence: repo + "\nclean checkout\n"}); err != nil {
		t.Fatal(err)
	}
	work(t, repo)
	if git(t, repo, "branch", "--show-current") != "main" || state(t, repo).Tasks[0].Status != "complete" {
		t.Fatal("old checkout request did not resume")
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

func TestTaskDetailShowsChangesAndSupportsFollowup(t *testing.T) {
	repo := initRepo(t)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Work = []string{"sh", "-ec", "echo release > .vibeq-change.md; echo 'VIBEQ_SUMMARY=Documented the release procedure.'"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "write release notes")
	work(t, repo)
	m = tui.New(repo)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	view := m.View()
	for _, part := range []string{"write release notes", "merge pending", "Documented the release procedure.", "Added .vibeq-change.md"} {
		if !strings.Contains(view, part) {
			t.Fatal(view)
		}
	}
	if strings.Contains(view, "model_review") {
		t.Fatal("phase log visible before opening activity")
	}
	typeText(&m, "l")
	if !strings.Contains(m.View(), "model_review") {
		t.Fatal(m.View())
	}
	typeText(&m, "f")
	submit(&m, "add a usage example")
	tasks := state(t, repo).Tasks
	if len(tasks) != 2 || !strings.Contains(tasks[1].Prompt, tasks[0].ID) || tasks[1].TargetBranch != tasks[0].TargetBranch {
		t.Fatalf("invalid follow-up: %+v", tasks)
	}
}

func TestGuidedSetupChooseFrontendAndCancel(t *testing.T) {
	repo := initRepo(t)
	cfgPath := paths.Config(repo)
	if err := os.WriteFile(cfgPath, []byte(`{"auto_merge":false,"commands":{"acceptance":["test","-s","README.md"]},"custom_note":"keep"}`), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(`#!/bin/sh
echo '{"type":"control_response","response":{"response":{"models":[{"value":"sonnet","supportedEffortLevels":["low","high","max"]}]}}}'
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	m := tui.New(repo)
	submit(&m, "/setup")
	if !strings.Contains(m.View(), "Choose your assistants") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyDown) // Design
	press(&m, tea.KeyEnter)
	for i := 0; !strings.Contains(m.View(), "> Claude Code") && i < 12; i++ {
		press(&m, tea.KeyDown)
	}
	next, load := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	if load == nil {
		t.Fatal("missing catalog request")
	}
	send(&m, load())
	press(&m, tea.KeyDown) // Sonnet
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "max") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyDown)
	press(&m, tea.KeyDown) // High
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "Claude Code · sonnet · high") {
		t.Fatal(m.View())
	}
	for range 4 {
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeyEnter)
	cfg, err := config.Load(repo)
	if err != nil || cfg.Team["frontend"] != (config.Assistant{Assistant: "claude", Model: "sonnet", Effort: "high"}) || cfg.AutoMerge || strings.Join(cfg.Commands.Acceptance, " ") != "test -s README.md" {
		t.Fatalf("saved settings: %+v %v", cfg, err)
	}
	saved, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(saved), "custom_note") {
		t.Fatalf("lost advanced setting: %s %v", saved, err)
	}
	submit(&m, "/setup")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyDown) // Inherit general
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEsc) // Discard
	after, err := os.ReadFile(cfgPath)
	if err != nil || string(after) != string(saved) {
		t.Fatalf("cancel changed settings: %s %v", after, err)
	}
}

func TestFirstTaskOpensSetupAndKeepsDraft(t *testing.T) {
	repo := initRepo(t)
	if err := os.WriteFile(paths.Config(repo), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Change the title")
	if !strings.Contains(m.View(), "Choose your assistants") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	if !strings.Contains(m.View(), "Change the title") || len(state(t, repo).Tasks) != 0 {
		t.Fatal(m.View())
	}
}

func TestFirstRequestExplainsWhenAssistantsWillStart(t *testing.T) {
	repo := initRepo(t)
	if err := os.WriteFile(paths.Config(repo), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveConflicts(repo, "propose"); err != nil {
		t.Fatal(err)
	}
	if !config.NeedsSetup(repo) {
		t.Fatal("conflict settings bypassed assistant setup")
	}
	if err := config.SaveAssistantLimit(repo, "codex", config.AssistantLimit{}, config.AssistantLimit{Parallel: 1}); err != nil {
		t.Fatal(err)
	}
	if !config.NeedsSetup(repo) {
		t.Fatal("limits bypassed assistant setup")
	}
	m := tui.New(repo)
	shows(t, &m, "No tasks yet", "/setup", "Choose your assistants")
	submit(&m, "Offer weekly emails")
	shows(t, &m, "Choose your assistants")
	for range 5 {
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeyEnter)
	shows(t, &m, "Offer weekly emails", "Work starts after planning", "merge automatically after checks", "/batch", "/bots")
	if strings.Contains(m.View(), "/setup") || config.NeedsSetup(repo) || len(state(t, repo).Tasks) != 0 {
		t.Fatal(m.View())
	}
	checkPanelSize(t, &m)
	m = tui.New(repo)
	submit(&m, "/merge manual")
	submit(&m, "/mode vibes")
	shows(t, &m, "You approve the plan first", "You approve each merge")
	submit(&m, "/mode vibe-maxing")
	shows(t, &m, "Review and checks are skipped", "Changes merge automatically")
	checkPanelSize(t, &m)
	typeText(&m, "Save a weekly email preference")
	press(&m, tea.KeyCtrlS)
	got := state(t, repo)
	if len(got.Tasks) != 1 || got.Tasks[0].Status != "backlog" {
		t.Fatal(got)
	}
}

func TestEditPhasePromptFromSlashPicker(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "/pro")
	press(&m, tea.KeyTab)
	if !strings.Contains(m.View(), "validation") {
		t.Fatal(m.View())
	}
	typeText(&m, "val")
	press(&m, tea.KeyEnter)
	typeText(&m, "Check keyboard access.")
	press(&m, tea.KeyEnter)
	typeText(&m, "Check the focus order.")
	press(&m, tea.KeyCtrlS)
	cfg, err := config.Load(repo)
	if err != nil || cfg.Prompts["validation"] != "Check keyboard access.\nCheck the focus order." {
		t.Fatalf("%v %q", err, cfg.Prompts)
	}
	submit(&m, "/prompts validation")
	press(&m, tea.KeyCtrlR)
	press(&m, tea.KeyEsc)
	submit(&m, "/prompts validation")
	if !strings.Contains(m.View(), "Check keyboard") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyCtrlR)
	press(&m, tea.KeyCtrlS)
	cfg, err = config.Load(repo)
	if err != nil || len(cfg.Prompts) != 0 {
		t.Fatalf("%v %q", err, cfg.Prompts)
	}
}

func TestAddLocalHarnessAndViewItsProjectUsage(t *testing.T) {
	repo := initRepo(t)
	harness := filepath.Join(t.TempDir(), "local assistant")
	if err := os.WriteFile(harness, []byte("#!/bin/sh\ncat > local.txt\nprintf 'Write the task file.\\nVIBEQ_TOKENS=1200\\n'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "/setup")
	press(&m, tea.KeyEnter)
	for i := 0; !strings.Contains(m.View(), "> Add an installed assistant") && i < 12; i++ {
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeyEnter)
	typeText(&m, harness)
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	typeText(&m, "local-model")
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyEnter)
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	cfg, err := config.Load(repo)
	if err != nil || cfg.Team["general"].Assistant != harness {
		t.Fatalf("%v %+v", err, cfg.Team)
	}
	submit(&m, "/mode vibe-maxing")
	submit(&m, "Use the local assistant")
	work(t, repo)
	m = tui.New(repo)
	if !strings.Contains(m.View(), "Project tokens · 2,400 · local-model 2,400") {
		t.Fatal(m.View())
	}
	submit(&m, "/tokens")
	if !strings.Contains(m.View(), "2,400  local-model") {
		t.Fatal(m.View())
	}
}

func TestQueueSettingsPickers(t *testing.T) {
	repo := initRepo(t)
	m := tui.New(repo)
	typeText(&m, "/par")
	press(&m, tea.KeyTab)
	if !strings.Contains(m.View(), "> 2 (current)") {
		t.Fatalf("default parallel limit missing from picker:\n%s", m.View())
	}
	typeText(&m, "5")
	press(&m, tea.KeyEnter)
	submit(&m, "/merge auto")
	reopened := tui.New(repo)
	submit(&reopened, "/parallel")
	if !strings.Contains(reopened.View(), "> 5 (current)") {
		t.Fatalf("custom work limit missing after reopening:\n%s", reopened.View())
	}
	press(&reopened, tea.KeyEsc)
	submit(&reopened, "/merge")
	if !strings.Contains(reopened.View(), "> auto (current)") {
		t.Fatalf("merge approval missing from picker:\n%s", reopened.View())
	}
	press(&reopened, tea.KeyDown)
	press(&reopened, tea.KeyEnter)
	settings, err := config.ReadQueue(repo)
	if err != nil || settings.ParallelTasks != 5 || settings.AutoMerge {
		t.Fatalf("saved settings %+v, error %v", settings, err)
	}
	if len(state(t, repo).Tasks) != 0 {
		t.Fatal("changing queue settings submitted a task")
	}
}
