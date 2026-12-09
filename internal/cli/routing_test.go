package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

func writeRouteConfig(t *testing.T, repo, parentCheck string) {
	t.Helper()
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 1
	cfg.Phases["planning"] = config.Phase{Harness: "codex"}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	cfg.Profiles = []config.Profile{
		{
			Name: "server-logic", Description: "API behavior",
			Harness: "codex", Model: "sol", Effort: "high",
			Work: []string{"sh", "-c", `case "$VIBEQ_PROMPT" in *corrective*) printf 'fixed\n' > api.txt ;; *) printf 'v1\n' > api.txt ;; esac`},
		},
		{
			Name: "frontend-web", Description: "Browser UI",
			Harness: "claude", Model: "sonnet", Effort: "medium",
			Work: []string{"sh", "-c", "printf 'ui\\n' > ui.txt"},
		},
	}
	plan := map[string]any{
		"deliverables": []map[string]any{
			{"key": "api", "profile": "server-logic", "prompt": "save preferences through the API", "check": "test -s api.txt"},
			{"key": "ui", "profile": "frontend-web", "prompt": "notification preferences page", "check": "test -s ui.txt", "depends_on": []string{"api"}},
		},
		"parent_check": parentCheck,
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "route.json")
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Route = []string{"cat", path}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
}

func subByKey(t *testing.T, task store.Task, key string) store.Subtask {
	t.Helper()
	for _, sub := range task.Subtasks {
		if sub.Key == key {
			return sub
		}
	}
	t.Fatalf("no subtask %s in %+v", key, task.Subtasks)
	return store.Subtask{}
}

const notifyPrompt = "Add a notification preferences page and save the settings through the API"

func TestSpecialtyAssignments(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeRouteConfig(t, repo, "true")
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	runWorker(t, repo, false)

	task := taskNamed(t, snap(t, repo), "notification")
	if len(task.Subtasks) != 2 {
		t.Fatalf("subtasks = %d", len(task.Subtasks))
	}
	api := subByKey(t, task, "api")
	ui := subByKey(t, task, "ui")
	if api.Profile == ui.Profile || api.Harness == ui.Harness || api.Model == ui.Model || api.Effort == ui.Effort {
		t.Fatalf("assignments were not distinct: api=%s/%s/%s/%s ui=%s/%s/%s/%s",
			api.Profile, api.Harness, api.Model, api.Effort, ui.Profile, ui.Harness, ui.Model, ui.Effort)
	}
	if api.Profile != "server-logic" || api.Harness != "codex" || ui.Profile != "frontend-web" || ui.Harness != "claude" {
		t.Fatalf("api=%+v ui=%+v", api, ui)
	}
}

func TestDependencyUsesLandedTip(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeRouteConfig(t, repo, "true")
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	runWorker(t, repo, false)

	task := taskNamed(t, snap(t, repo), "notification")
	api := subByKey(t, task, "api")
	ui := subByKey(t, task, "ui")
	if api.Status != "merge_pending" {
		t.Fatalf("api status %s", api.Status)
	}
	if ui.Status != "queued" || ui.BaseCommit != "" || ui.CandidateCommit != "" {
		t.Fatalf("ui started before its dependency landed: %+v", ui)
	}
	linked := false
	for _, dep := range task.Dependencies {
		if dep.SubtaskID == ui.ID && dep.DependsOn == api.ID {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("dependencies = %+v", task.Dependencies)
	}

	run(t, repo, "merge", api.ID)
	runWorker(t, repo, false)
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	task = taskNamed(t, snap(t, repo), "notification")
	api = subByKey(t, task, "api")
	ui = subByKey(t, task, "ui")
	if api.Status != "complete" || api.LandingCommit != tip {
		t.Fatalf("api did not land: %+v tip %s", api, tip)
	}
	if ui.BaseCommit != tip {
		t.Fatalf("ui base %s, landed tip %s", ui.BaseCommit, tip)
	}
	var work string
	for _, phase := range ui.Phases {
		if phase.Phase == "work" && phase.Status == "passed" {
			work = phase.CommitID
		}
	}
	if work == "" || parent(t, repo, work) != tip {
		t.Fatalf("ui work %s parent %s, want tip %s", work, parent(t, repo, work), tip)
	}
	if git(t, repo, "show", tip+":api.txt") != "v1" {
		t.Fatal("landed api file is not the api subtask")
	}
}

func TestCorrectiveSubtask(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeRouteConfig(t, repo, "if grep -q fixed api.txt && test -f ui.txt; then exit 0; fi; echo VIBEQ_FIX=api; exit 1")
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	runWorker(t, repo, false)
	api := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	run(t, repo, "merge", api.ID)
	runWorker(t, repo, false)

	tip := git(t, repo, "rev-parse", "refs/heads/main")
	ui := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "ui")
	if ui.Status != "merge_pending" {
		t.Fatalf("ui status %s", ui.Status)
	}
	run(t, repo, "merge", ui.ID)
	runWorker(t, repo, false)

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("failed parent check moved the branch")
	}
	task := taskNamed(t, snap(t, repo), "notification")
	if task.Status == "complete" {
		t.Fatal("parent completed before the corrective subtask landed")
	}
	ui = subByKey(t, task, "ui")
	if ui.Status == "complete" || !ui.Held {
		t.Fatalf("ui was not held: %+v", ui)
	}
	var fix store.Subtask
	for _, sub := range task.Subtasks {
		if sub.Corrective {
			fix = sub
		}
	}
	if fix.ID == "" || fix.Corrects != "api" || !strings.Contains(fix.Prompt, "corrective") {
		t.Fatalf("corrective subtask = %+v", fix)
	}
	if fix.Status != "merge_pending" {
		t.Fatalf("corrective status %s", fix.Status)
	}
	prove(t, "corrective subtask")

	run(t, repo, "merge", fix.ID)
	runWorker(t, repo, false)
	done := taskNamed(t, snap(t, repo), "notification")
	if done.Status != "complete" {
		t.Fatalf("parent after corrective: %+v", done.Parent)
	}
	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if git(t, repo, "show", landed+":api.txt") != "fixed" || git(t, repo, "show", landed+":ui.txt") != "ui" {
		t.Fatalf("tree api=%q ui=%q", git(t, repo, "show", landed+":api.txt"), git(t, repo, "show", landed+":ui.txt"))
	}
	ui = subByKey(t, done, "ui")
	if ui.Status != "complete" {
		t.Fatalf("ui status %s", ui.Status)
	}
}

func TestParentCheckRetryLimitZero(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeRouteConfig(t, repo, "if grep -q fixed api.txt && test -f ui.txt; then exit 0; fi; echo VIBEQ_FIX=api; exit 1")
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RetryLimit = 0
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	runWorker(t, repo, false)
	api := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	run(t, repo, "merge", api.ID)
	runWorker(t, repo, false)
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	ui := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "ui")
	run(t, repo, "merge", ui.ID)
	runWorker(t, repo, false)

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("retry limit moved the branch")
	}
	got := snap(t, repo)
	task := taskNamed(t, got, "notification")
	if task.Status == "complete" {
		t.Fatal("parent completed without a passing check")
	}
	for _, sub := range task.Subtasks {
		if sub.Corrective || strings.Contains(sub.Key, "fix") {
			t.Fatalf("retry limit 0 created %s", sub.Key)
		}
	}
	ui = subByKey(t, task, "ui")
	if ui.Status == "complete" || !ui.NeedsInput {
		t.Fatalf("parent check did not need input: %+v", ui)
	}
	if !strings.HasPrefix(openInput(t, got, task.ID).Summary, "corrective retry limit exhausted") {
		t.Fatalf("summary %q", openInput(t, got, task.ID).Summary)
	}
	if git(t, repo, "show", tip+":api.txt") != "v1" {
		t.Fatal("landed api file changed")
	}
}

func TestRouteResumeDoesNotDuplicate(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeRouteConfig(t, repo, "true")
	armFault(t, repo, engine.FaultAfterRoute)
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	runWorker(t, repo, true)
	os.Remove(paths.Fault(repo))

	task := taskNamed(t, snap(t, repo), "notification")
	if len(task.Subtasks) != 2 {
		t.Fatalf("stored subtasks = %d", len(task.Subtasks))
	}
	ids := map[string]string{}
	for _, sub := range task.Subtasks {
		if sub.CandidateCommit != "" || sub.BaseCommit != "" {
			t.Fatalf("dispatch started %s before resume", sub.Key)
		}
		ids[sub.Key] = sub.ID
	}
	runWorker(t, repo, false)
	again := taskNamed(t, snap(t, repo), "notification")
	if len(again.Subtasks) != 2 {
		t.Fatalf("resume created subtasks: %d", len(again.Subtasks))
	}
	for _, sub := range again.Subtasks {
		if ids[sub.Key] != sub.ID {
			t.Fatalf("subtask id changed for %s: %s -> %s", sub.Key, ids[sub.Key], sub.ID)
		}
	}
	prove(t, "duplicate dispatch does not create subtasks")
}
