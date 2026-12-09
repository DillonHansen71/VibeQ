package cli_test

import (
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestVibesPlanSurvivesRestartAndRevision(t *testing.T) {
	repo := initRepo(t)
	writeRouteConfig(t, repo, "test -f ui.txt")
	run(t, repo, "schedule", "add", "--branch", "main", "--mode", "vibes", notifyPrompt)
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "notification")
	if task.Mode != "vibes" || !task.NeedsInput {
		t.Fatalf("missing plan gate: %+v", task.Parent)
	}
	if cli.Run([]string{"--repo", repo, "retry", task.ID}) == 0 {
		t.Fatal("retry approved a plan")
	}
	run(t, repo, "revise", task.ID, "Include keyboard support")
	run(t, repo, "worker", "--once")
	before := snap(t, repo)
	task = taskNamed(t, before, "notification")
	proposal := openInput(t, before, task.ID)
	for _, want := range []string{"keyboard support", "Depends on api", "frontend-web", "test -f ui.txt"} {
		if !strings.Contains(proposal.Evidence, want) {
			t.Fatalf("proposal missing %q: %s", want, proposal.Evidence)
		}
	}
	if len(task.Subtasks) != 2 {
		t.Fatalf("got %d proposed children", len(task.Subtasks))
	}
	for _, sub := range task.Subtasks {
		if len(sub.Phases) > 0 {
			t.Fatal("child started before approval")
		}
	}
	run(t, repo, "approve", task.ID)
	run(t, repo, "worker", "--once")
	task = taskNamed(t, snap(t, repo), "notification")
	sub := subByKey(t, task, "api")
	if sub.Status != "merge_pending" || sub.MergeRequested {
		t.Fatalf("approval did not dispatch work: %+v", sub)
	}
}

func TestMaxSkipsVerificationThroughLanding(t *testing.T) {
	for _, children := range []bool{false, true} {
		name := "childless"
		if children {
			name = "routed"
		}
		t.Run(name, func(t *testing.T) {
			repo := initRepo(t)
			if children {
				writeRouteConfig(t, repo, "false")
			}
			cfg, err := config.Load(repo)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Commands.Acceptance = []string{"false"}
			cfg.Commands.Review = []string{"false"}
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			run(t, repo, "submit", "--mode", "vibe-max", "--check", "false", "--branch", "main", "max task")
			run(t, repo, "worker", "--once")
			task := taskNamed(t, snap(t, repo), "max task")
			checkSkipped := func(phases []store.PhaseAttempt, commit string, names ...string) {
				t.Helper()
				for _, name := range names {
					count := 0
					for _, p := range phases {
						if p.Phase == name {
							count++
							if p.Status != "skipped" || p.CommitID != commit {
								t.Fatalf("unexpected %s: %+v", name, p)
							}
						}
					}
					if count != 1 {
						t.Fatalf("%s recorded %d times", name, count)
					}
				}
			}
			if children {
				for _, key := range []string{"api", "ui"} {
					sub := subByKey(t, task, key)
					checkSkipped(sub.Phases, sub.CandidateCommit, "model_review", "acceptance")
					task = taskNamed(t, snap(t, repo), "max task")
					sub = subByKey(t, task, key)
					checkSkipped(sub.Phases, sub.LandingCommit, "merge_acceptance")
				}
				checkSkipped(task.Phases, task.LandingCommit, "parent_check", "submitted_check")
			} else {
				checkSkipped(task.Phases, task.CandidateCommit, "model_review", "acceptance")
				task = taskNamed(t, snap(t, repo), "max task")
				checkSkipped(task.Phases, task.LandingCommit, "merge_acceptance")
			}
			if task.Status != "complete" {
				t.Fatalf("did not land: %+v", task.Parent)
			}
		})
	}
}

func TestApprovedPlanRechecksReworkedCandidate(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.Commands.Acceptance = []string{"test", "-f", "fix"}
	cfg.Commands.Rework = []string{"touch", "fix"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--mode", "vibes", "--branch", "main", "fix candidate")
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "fix candidate")
	run(t, repo, "approve", task.ID)
	run(t, repo, "worker", "--once")
	task = taskNamed(t, snap(t, repo), "fix candidate")
	in := openInput(t, snap(t, repo), task.ID)
	if in.BlockedTransition != "rework_plan" || !strings.Contains(in.Evidence, "Rework plan") {
		t.Fatalf("missing repair proposal: %+v", in)
	}
	run(t, repo, "revise", task.ID, "use a targeted fix")
	run(t, repo, "worker", "--once")
	if !strings.Contains(openInput(t, snap(t, repo), task.ID).Evidence, "targeted fix") {
		t.Fatal("discussion was lost")
	}
	if cli.Run([]string{"--repo", repo, "retry", task.ID}) == 0 {
		t.Fatal("retry bypassed an open repair plan")
	}
	run(t, repo, "approve", task.ID)
	processing := snap(t, repo)
	if taskNamed(t, processing, "fix candidate").NeedsInput || len(processing.Inputs) != 1 || processing.Inputs[0].WorkerActivity() != "Applying the approved rework plan" {
		t.Fatal("approved repair still asks the user for input")
	}
	run(t, repo, "worker", "--once")
	task = taskNamed(t, snap(t, repo), "fix candidate")
	if task.Status != "merge_pending" {
		t.Fatalf("rework did not recover: %+v", task)
	}
	for _, name := range []string{"model_review", "acceptance", "rework"} {
		found := false
		for _, p := range task.Phases {
			if p.Phase == name && p.Status == "passed" && p.CommitID == task.CandidateCommit {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %s on repaired candidate", name)
		}
	}
}

func TestVibesSingleDeliverableUsesApprovedInstructionsAndChecks(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.Commands.Route = []string{"echo", `{"deliverables":[{"key":"doc","prompt":"include examples","check":"grep -q examples .vibeq-change.md"}],"parent_check":"false"}`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "--mode", "vibes", "write a guide")
	run(t, repo, "worker", "--once")
	state := snap(t, repo)
	task := taskNamed(t, state, "guide")
	in := openInput(t, state, task.ID)
	if !strings.Contains(in.Evidence, "include examples") || !strings.Contains(in.Evidence, "false") {
		t.Fatal(in)
	}
	run(t, repo, "approve", task.ID)
	run(t, repo, "worker", "--once")
	state = snap(t, repo)
	task = taskNamed(t, state, "guide")
	if !strings.Contains(git(t, repo, "show", task.CandidateCommit+":.vibeq-change.md"), "include examples") || openInput(t, state, task.ID).Phase != "acceptance" {
		t.Fatal(task)
	}
}

func TestVibingPlansWithHistoryAndExhaustsRepairBudget(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-ec", `request=$(cat); test -n "$request"; printf 'Inspect this revision and implement it. History: %s\n' "$VIBEQ_TASK_CONTEXT"`}
	cfg.Commands.Work = []string{"sh", "-ec", `printf '%s\n' "$VIBEQ_PROMPT" > "$VIBEQ_TASK_ID"`}
	cfg.Commands.Rework = []string{"sh", "-ec", `case "$VIBEQ_PLAN" in *"create sentinel"*) touch sentinel;; *) echo attempt >> repairs;; esac`}
	cfg.RetryLimit = 2
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "earlier task")
	run(t, repo, "worker", "--once")
	run(t, repo, "submit", "--branch", "main", "--check", "test -f sentinel || { echo missing-sentinel; exit 1; }", "second task")
	run(t, repo, "worker", "--once")
	state := snap(t, repo)
	task := taskNamed(t, state, "second task")
	if got := git(t, repo, "show", task.CandidateCommit+":"+task.ID); !strings.Contains(got, "earlier task") || !strings.Contains(got, "Approved plan") {
		t.Fatalf("missing approved plan/history: %s", got)
	}
	if got := git(t, repo, "show", task.CandidateCommit+":repairs"); got != "attempt\nattempt" {
		t.Fatalf("repair attempts: %q", got)
	}
	in := openInput(t, state, task.ID)
	if !strings.Contains(in.Summary, "missing-sentinel") || in.BlockedTransition != "rework_plan" {
		t.Fatal(in)
	}
	run(t, repo, "revise", task.ID, "create sentinel")
	run(t, repo, "worker", "--once")
	if !taskNamed(t, snap(t, repo), "second task").NeedsInput {
		t.Fatal("discussion was treated as approval")
	}
	run(t, repo, "approve", task.ID)
	run(t, repo, "worker", "--once")
	if taskNamed(t, snap(t, repo), "second task").Status != "complete" {
		t.Fatal("approved repair failed to land")
	}
}
