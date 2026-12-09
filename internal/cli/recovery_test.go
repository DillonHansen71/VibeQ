package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

func conflictRepo(t *testing.T, policy, rework string) (string, string) {
	t.Helper()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.ConflictPolicy = policy
	cfg.Commands.Work = []string{"sh", "-c", "printf 'task\\n' > README.md"}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	if rework != "" {
		cfg.Commands.Rework = []string{"sh", "-c", rework}
	}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "rewrite the readme")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "readme")
	if task.Status != "merge_pending" {
		t.Fatalf("status %s", task.Status)
	}
	side := filepath.Join(t.TempDir(), "side")
	git(t, repo, "worktree", "add", side, "main")
	if err := os.WriteFile(filepath.Join(side, "README.md"), []byte("moved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, side, "add", "README.md")
	git(t, side, "commit", "-m", "move readme")
	git(t, side, "switch", "--detach")
	return repo, side
}

func TestConflictNeedsInput(t *testing.T) {
	exitIfChild()
	repo, side := conflictRepo(t, "needs_input", "")
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	dirty := filepath.Join(side, "local.txt")
	if err := os.WriteFile(dirty, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := taskNamed(t, snap(t, repo), "readme")
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("conflict moved the branch")
	}
	body, err := os.ReadFile(dirty)
	if err != nil || string(body) != "keep me\n" {
		t.Fatalf("conflict changed the checkout: %v %q", err, body)
	}
	got := snap(t, repo)
	task = taskNamed(t, got, "readme")
	if task.Status == "complete" || !task.NeedsInput {
		t.Fatalf("conflict did not need input: %+v", task.Parent)
	}
	in := openInput(t, got, task.ID)
	if !strings.Contains(in.Summary, "merge conflict") {
		t.Fatalf("summary %q", in.Summary)
	}
	if git(t, repo, "show", tip+":README.md") != "moved" {
		t.Fatal("target tree changed")
	}
	prove(t, "both conflict policies")
}

func TestConflictRework(t *testing.T) {
	exitIfChild()
	repo, _ := conflictRepo(t, "rework", "printf 'resolved\\n' > README.md")
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	task := taskNamed(t, snap(t, repo), "readme")
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)

	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if landed == tip {
		t.Fatal("rework did not land")
	}
	if git(t, repo, "show", landed+":README.md") != "resolved" {
		t.Fatalf("readme = %q", git(t, repo, "show", landed+":README.md"))
	}
	done := taskNamed(t, snap(t, repo), "readme")
	if done.Status != "complete" || done.LandingCommit != landed {
		t.Fatalf("after rework: %+v", done.Parent)
	}
	prove(t, "both conflict policies")
}

func TestReworkExhausted(t *testing.T) {
	exitIfChild()
	repo, _ := conflictRepo(t, "rework", "echo no >&2; exit 1")
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	task := taskNamed(t, snap(t, repo), "readme")
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("exhausted rework moved the branch")
	}
	got := snap(t, repo)
	task = taskNamed(t, got, "readme")
	if task.Status == "complete" || !task.NeedsInput {
		t.Fatalf("exhausted rework: %+v", task.Parent)
	}
	in := openInput(t, got, task.ID)
	if in.Summary != "rework exhausted" {
		t.Fatalf("summary %q", in.Summary)
	}
}

func TestRetryParentResumesSpecialist(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	cfg.Profiles = []config.Profile{
		{Name: "server-logic", Harness: "codex", Model: "sol", Effort: "high", Work: []string{"/no/such/vibeq-specialist"}},
		{Name: "frontend-web", Harness: "claude", Model: "sonnet", Effort: "low", Work: []string{"sh", "-c", "printf 'ui\\n' > ui.txt"}},
	}
	raw := []byte(`{"deliverables":[
		{"key":"api","profile":"server-logic","prompt":"save preferences through the API","check":"true"},
		{"key":"ui","profile":"frontend-web","prompt":"notification preferences page","check":"test -s ui.txt"}
	],"parent_check":"true"}`)
	path := filepath.Join(repo, "route.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Route = []string{"cat", path}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "Add a notification preferences page and save the settings through the API")
	runWorker(t, repo, false)

	task := taskNamed(t, snap(t, repo), "notification")
	if !task.NeedsInput {
		t.Fatal("status would not show the parent as needing input")
	}
	api := subByKey(t, task, "api")
	ui := subByKey(t, task, "ui")
	if !api.NeedsInput {
		t.Fatalf("missing specialist did not need input: %+v", api)
	}
	if ui.Status != "merge_pending" {
		t.Fatalf("sibling status %s", ui.Status)
	}
	failed := failedPhaseCount(api, "work")
	if failed < 1 {
		t.Fatal("specialist did not run")
	}
	run(t, repo, "retry", task.ID)

	task = taskNamed(t, snap(t, repo), "notification")
	api = subByKey(t, task, "api")
	ui = subByKey(t, task, "ui")
	if api.NeedsInput || api.Status != "running" {
		t.Fatalf("parent retry did not resume the child: %+v", api)
	}
	if task.NeedsInput {
		t.Fatal("parent still needs input after retry")
	}
	if ui.Status != "merge_pending" || ui.NeedsInput {
		t.Fatalf("parent retry changed the sibling: %+v", ui)
	}
	runWorker(t, repo, false)
	task = taskNamed(t, snap(t, repo), "notification")
	api = subByKey(t, task, "api")
	if !api.NeedsInput || failedPhaseCount(api, "work") <= failed {
		t.Fatalf("resumed specialist did not run again: %+v failed %d", api, failedPhaseCount(api, "work"))
	}
	if openInput(t, snap(t, repo), task.ID).Summary == "" {
		t.Fatal("resumed specialist left no open input")
	}
	run(t, repo, "retry", api.ID)
	runWorker(t, repo, false)
	api = subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	if failedPhaseCount(api, "work") <= failed+1 {
		t.Fatalf("subtask retry did not run the specialist: %+v", api)
	}
}

func failedPhaseCount(sub store.Subtask, phase string) int {
	n := 0
	for _, p := range sub.Phases {
		if p.Phase == phase && p.Status == "failed" {
			n++
		}
	}
	return n
}

func TestUnavailableSpecialistSiblingContinues(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	cfg.Profiles = []config.Profile{
		{Name: "server-logic", Harness: "codex", Model: "sol", Effort: "high", Work: []string{"/no/such/vibeq-specialist"}},
		{Name: "frontend-web", Harness: "claude", Model: "sonnet", Effort: "low", Work: []string{"sh", "-c", "printf 'ui\\n' > ui.txt"}},
	}
	raw := []byte(`{"deliverables":[
		{"key":"api","profile":"server-logic","prompt":"save preferences through the API","check":"true"},
		{"key":"ui","profile":"frontend-web","prompt":"notification preferences page","check":"test -s ui.txt"}
	],"parent_check":"true"}`)
	path := filepath.Join(repo, "route.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Route = []string{"cat", path}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "Add a notification preferences page and save the settings through the API")
	runWorker(t, repo, false)

	task := taskNamed(t, snap(t, repo), "notification")
	api := subByKey(t, task, "api")
	ui := subByKey(t, task, "ui")
	if !api.NeedsInput || api.Status == "complete" {
		t.Fatalf("missing specialist did not need input: %+v", api)
	}
	if ui.Status != "merge_pending" || ui.NeedsInput {
		t.Fatalf("sibling did not continue: %+v", ui)
	}
	run(t, repo, "merge", ui.ID)
	runWorker(t, repo, false)
	task = taskNamed(t, snap(t, repo), "notification")
	api = subByKey(t, task, "api")
	ui = subByKey(t, task, "ui")
	if !api.NeedsInput {
		t.Fatal("sibling merge cleared the specialist input")
	}
	if ui.Status != "complete" {
		t.Fatalf("sibling status %s", ui.Status)
	}
	if git(t, repo, "show", "refs/heads/main:ui.txt") != "ui" {
		t.Fatal("sibling did not land")
	}
}

func subtaskConflictRepo(t *testing.T, policy, rework string) (string, string) {
	t.Helper()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.ConflictPolicy = policy
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	if rework != "" {
		cfg.Commands.Rework = []string{"sh", "-c", rework}
	}
	cfg.Profiles = []config.Profile{
		{Name: "server-logic", Harness: "codex", Model: "sol", Effort: "high", Work: []string{"sh", "-c", "printf 'task\\n' > README.md"}},
		{Name: "frontend-web", Harness: "claude", Model: "sonnet", Effort: "low", Work: []string{"sh", "-c", "printf 'ui\\n' > ui.txt"}},
	}
	raw := []byte(`{"deliverables":[
		{"key":"api","profile":"server-logic","prompt":"rewrite the readme through the API","check":"true"},
		{"key":"ui","profile":"frontend-web","prompt":"notification preferences page","check":"test -s ui.txt"}
	],"parent_check":"true"}`)
	path := filepath.Join(repo, "route.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Route = []string{"cat", path}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "Add a notification preferences page and save the settings through the API")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "notification")
	api := subByKey(t, task, "api")
	ui := subByKey(t, task, "ui")
	if api.Status != "merge_pending" || api.CandidateCommit == "" {
		t.Fatalf("api was not ready to merge: %+v", api)
	}
	if ui.Status != "merge_pending" {
		t.Fatalf("ui status %s", ui.Status)
	}
	side := filepath.Join(t.TempDir(), "side")
	git(t, repo, "worktree", "add", side, "main")
	if err := os.WriteFile(filepath.Join(side, "README.md"), []byte("moved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, side, "add", "README.md")
	git(t, side, "commit", "-m", "move readme")
	git(t, side, "switch", "--detach")
	return repo, side
}

func TestSubtaskConflictNeedsInput(t *testing.T) {
	exitIfChild()
	repo, side := subtaskConflictRepo(t, "needs_input", "")
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	dirty := filepath.Join(side, "local.txt")
	if err := os.WriteFile(dirty, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	api := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	run(t, repo, "merge", api.ID)
	runWorker(t, repo, false)

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("subtask conflict moved the branch")
	}
	body, err := os.ReadFile(dirty)
	if err != nil || string(body) != "keep me\n" {
		t.Fatalf("subtask conflict changed the checkout: %v %q", err, body)
	}
	got := snap(t, repo)
	task := taskNamed(t, got, "notification")
	api = subByKey(t, task, "api")
	if api.Status == "complete" || !api.NeedsInput {
		t.Fatalf("subtask conflict did not need input: %+v", api)
	}
	if openInput(t, got, task.ID).Summary != "merge conflict" {
		t.Fatalf("summary %q", openInput(t, got, task.ID).Summary)
	}
	if git(t, repo, "show", tip+":README.md") != "moved" {
		t.Fatal("target tree changed")
	}
}

func TestSubtaskConflictRework(t *testing.T) {
	exitIfChild()
	repo, _ := subtaskConflictRepo(t, "rework", "printf 'resolved\\n' > README.md")
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	api := subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	run(t, repo, "merge", api.ID)
	runWorker(t, repo, false)

	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if landed == tip {
		t.Fatal("subtask rework did not land")
	}
	if parent(t, repo, landed) != tip {
		t.Fatal("subtask rework did not land on the moved tip")
	}
	if git(t, repo, "show", landed+":README.md") != "resolved" {
		t.Fatalf("readme = %q", git(t, repo, "show", landed+":README.md"))
	}
	api = subByKey(t, taskNamed(t, snap(t, repo), "notification"), "api")
	if api.Status != "complete" || api.LandingCommit != landed {
		t.Fatalf("after subtask rework: %+v", api)
	}
}

func TestScheduleSingleOccurrence(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.Commands.Work = []string{"sh", "-c", "printf 'scheduled\\n' > marker.txt"}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "branch", "feature", "main")
	run(t, repo, "schedule", "add", "--branch", "feature", "--timezone", "UTC", "--missed", "skip", "write the schedule marker")
	runWorker(t, repo, false)

	s := snap(t, repo)
	if len(s.Tasks) != 1 {
		t.Fatalf("occurrences = %d", len(s.Tasks))
	}
	task := s.Tasks[0]
	if task.TargetBranch != "feature" || task.Status != "merge_pending" {
		t.Fatalf("occurrence: %+v", task.Parent)
	}
	if !strings.Contains(task.Prompt, "schedule marker") {
		t.Fatalf("prompt %q", task.Prompt)
	}
	runWorker(t, repo, false)
	again := snap(t, repo)
	if len(again.Tasks) != 1 || again.Tasks[0].ID != task.ID || again.Tasks[0].Status != "merge_pending" {
		t.Fatalf("second tick changed occurrences: %+v", again.Tasks)
	}
	if git(t, repo, "rev-parse", "refs/heads/feature") != task.BaseCommit {
		t.Fatal("schedule moved its target branch before merge")
	}
	prove(t, "schedule single occurrence")
}

func TestUpstreamInvalidation(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, repo, "init", "--bare", "-b", "main", bare)
	git(t, repo, "push", bare, "refs/heads/main:refs/heads/main")
	writeConfig(t, repo)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Remote = config.Remote{URL: bare, Base: "main", Upstream: true}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	armFault(t, repo, engine.FaultBeforeRefUpdate)
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, true)
	os.Remove(paths.Fault(repo))

	mid := snap(t, repo)
	var prepared string
	for _, att := range mid.Merges {
		if att.ParentID == task.ID && att.Status == "open" {
			prepared = att.LandingCommit
		}
	}
	if prepared == "" {
		t.Fatal("no prepared landing")
	}
	clone := filepath.Join(t.TempDir(), "up")
	git(t, repo, "clone", bare, clone)
	if err := os.WriteFile(filepath.Join(clone, "upstream.txt"), []byte("up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "add", "upstream.txt")
	git(t, clone, "commit", "-m", "upstream")
	git(t, clone, "push", "origin", "HEAD:main")

	// The target is held by the user while the remote is ahead. Preserve both
	// staged and unstaged edits across the blocked attempt, then resume it.
	git(t, repo, "switch", "main")
	local := git(t, repo, "rev-parse", "main")
	readme := filepath.Join(repo, "README.md")
	if err := os.WriteFile(readme, []byte("staged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "README.md")
	if err := os.WriteFile(readme, []byte("unstaged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	index := git(t, repo, "write-tree")
	dirty := git(t, repo, "diff")
	runWorker(t, repo, false)
	blocked := taskNamed(t, snap(t, repo), "alpha")
	if !blocked.NeedsInput || git(t, repo, "rev-parse", "main") != local ||
		git(t, repo, "write-tree") != index || git(t, repo, "diff") != dirty {
		t.Fatal("upstream integration changed the checked-out target")
	}
	git(t, repo, "switch", "--detach")
	run(t, repo, "retry", task.ID)

	runWorker(t, repo, false)
	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if landed == prepared {
		t.Fatal("prepared landing was delivered after the upstream moved")
	}
	if git(t, repo, "show", landed+":upstream.txt") != "up" || git(t, repo, "show", landed+":alpha.txt") != "alpha" {
		t.Fatal("rebuilt landing is missing the upstream update or the task file")
	}
	if parent(t, repo, landed) == parent(t, repo, prepared) {
		t.Fatal("landing was not rebuilt onto the new tip")
	}
	done := taskNamed(t, snap(t, repo), "alpha")
	if done.Status != "complete" || done.LandingCommit != landed {
		t.Fatalf("after upstream: %+v", done.Parent)
	}
	prove(t, "upstream invalidation")
}

func TestPushAndPullRequest(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, repo, "init", "--bare", "-b", "main", bare)
	git(t, repo, "push", bare, "refs/heads/main:refs/heads/main")
	writeConfig(t, repo)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Remote = config.Remote{URL: bare, Base: "main", Push: true, PR: true}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)

	done := taskNamed(t, snap(t, repo), "alpha")
	if done.Status != "complete" || done.LandingCommit == "" {
		t.Fatalf("not landed: %+v", done.Parent)
	}
	remote := git(t, bare, "rev-parse", "refs/heads/main")
	if remote != done.LandingCommit {
		t.Fatalf("remote %s, landing %s", remote, done.LandingCommit)
	}
	if git(t, bare, "show", remote+":alpha.txt") != "alpha" {
		t.Fatal("push did not publish the task file")
	}
	prove(t, "push")

	prs := snap(t, repo).PRs
	if len(prs) != 1 {
		t.Fatalf("prs = %+v", prs)
	}
	pr := prs[0]
	if pr.BaseBranch != "main" || pr.HeadBranch != "main" || pr.HeadCommit != done.LandingCommit || !strings.Contains(pr.Commits, done.LandingCommit) {
		t.Fatalf("pr = %+v", pr)
	}
	if pr.Remote != bare {
		t.Fatalf("pr remote %s", pr.Remote)
	}
	prove(t, "PR against the test remote")
}

func TestScheduleStoredFields(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	run(t, repo, "schedule", "add", "--branch", "main", "--timezone", "America/Chicago", "--missed", "skip", "--name", "nightly", "stored schedule")
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	due, err := st.DueSchedules(store.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].TargetBranch != "main" || due[0].Timezone != "America/Chicago" || due[0].MissedRun != "skip" || due[0].Mode != "vibing" {
		t.Fatalf("schedule = %+v", due)
	}
}
