package cli_test

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

func TestLandingIncludesAllHarnessCommits(t *testing.T) {
	for _, scenario := range []string{"original target", "advanced target", "legacy prepared landing"} {
		t.Run(scenario, func(t *testing.T) {
			repo := initRepo(t)
			cfg := config.Default()
			cfg.AutoMerge = false // Exercise the explicit merge workflow.
			cfg.Commands.Work = []string{"sh", "-ec", `
echo one > first
git add first
git -c user.name=test -c user.email=test@local commit -m first
echo two > second`}
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			run(t, repo, "submit", "--branch", "main", "--check", "test -f first && test -f second", "two commits")
			run(t, repo, "worker", "--once")
			task := taskNamed(t, snap(t, repo), "two commits")
			if git(t, repo, "rev-list", "--count", task.BaseCommit+".."+task.CandidateCommit) != "2" {
				t.Fatal("expected two harness commits")
			}
			if scenario == "advanced target" {
				git(t, repo, "switch", "main")
				if err := os.WriteFile(filepath.Join(repo, "other"), []byte("external"), 0644); err != nil {
					t.Fatal(err)
				}
				git(t, repo, "add", "other")
				git(t, repo, "commit", "-m", "advance")
				git(t, repo, "switch", "--detach")
			}
			tip := git(t, repo, "rev-parse", "main")
			run(t, repo, "merge", task.ID)
			if scenario == "legacy prepared landing" {
				// The older worker cherry-picked only the tip commit and persisted
				// the resulting landing before updating the branch.
				git(t, repo, "cherry-pick", task.CandidateCommit)
				incomplete := git(t, repo, "rev-parse", "HEAD")
				st, err := store.Open(repo)
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				if err := st.CreateMergeAttempt(store.MergeAttempt{
					ID: "old-attempt", ParentID: task.ID, Branch: "main", Status: "open",
					ExpectedCommit: tip, LandingCommit: incomplete,
				}); err != nil {
					t.Fatal(err)
				}
				markLegacySubmission(t, repo)
			}
			run(t, repo, "worker", "--once")
			task = taskNamed(t, snap(t, repo), "two commits")
			if task.Status != "complete" || parent(t, repo, "main") != tip ||
				git(t, repo, "show", "main:first") != "one" || git(t, repo, "show", "main:second") != "two" {
				t.Fatalf("incomplete landing: %+v", task.Parent)
			}
			if scenario == "advanced target" && git(t, repo, "show", "main:other") != "external" {
				t.Fatal("external change missing from landing")
			}
		})
	}
}

func TestWaitingParentDoesNotStarveQueuedTask(t *testing.T) {
	repo := initRepo(t)
	writeRouteConfig(t, repo, "")
	run(t, repo, "submit", "--branch", "main", notifyPrompt)
	run(t, repo, "worker", "--once")
	writeConfig(t, repo)
	run(t, repo, "submit", "--branch", "main", "add alpha marker")
	run(t, repo, "worker", "--once")
	state := snap(t, repo)
	old := taskNamed(t, state, "notification")
	if old.Status != "running" || subByKey(t, old, "api").Status != "merge_pending" || subByKey(t, old, "ui").Status != "queued" {
		t.Fatal("expected first parent to be waiting for approval")
	}
	if later := taskNamed(t, state, "alpha"); later.Status != "merge_pending" {
		t.Fatalf("later task was starved: %s", later.Status)
	}
}

func TestSubmittedAndRoutedChecksGateFinalLanding(t *testing.T) {
	for _, tc := range []struct {
		name, submitted, routed string
		legacy, passes          bool
	}{
		{"user rejects", "false", "", false, false},
		{"router rejects", "true", "false", false, false},
		{"combined work passes", "test -f api.txt && test -f ui.txt", "test -f ui.txt", false, true},
		{"old snapshot with shell override", "false", "true", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := initRepo(t)
			writeRouteConfig(t, repo, tc.routed)
			cfg, err := config.Load(repo)
			if err != nil {
				t.Fatal(err)
			}
			cfg.RetryLimit = 0
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			if tc.legacy {
				cfg, err := config.Load(repo)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Commands.Acceptance = []string{"sh", "-c", tc.submitted}
				if err := config.Save(repo, cfg); err != nil {
					t.Fatal(err)
				}
			}
			run(t, repo, "submit", "--branch", "main", "--check", tc.submitted, notifyPrompt)
			// Simulate an upgraded row with the override stored only in config_snapshot.
			if tc.legacy {
				markLegacySubmission(t, repo)
			}
			run(t, repo, "worker", "--once")
			task := taskNamed(t, snap(t, repo), "notification")
			run(t, repo, "merge", subByKey(t, task, "api").ID)
			run(t, repo, "worker", "--once")
			tip := git(t, repo, "rev-parse", "main")
			run(t, repo, "merge", subByKey(t, task, "ui").ID)
			run(t, repo, "worker", "--once")
			state := snap(t, repo)
			task = taskNamed(t, state, "notification")
			if tc.passes {
				if task.Status != "complete" || passedCommit(t, task, "submitted_check") != task.LandingCommit ||
					passedCommit(t, task, "parent_check") != task.LandingCommit {
					t.Fatal("both checks must pass on the final landing")
				}
				return
			}
			if !task.NeedsInput || task.Status == "complete" || git(t, repo, "rev-parse", "main") != tip {
				t.Fatalf("failed criterion allowed delivery: %+v", task.Parent)
			}
			failure := openInput(t, state, task.ID)
			if !strings.Contains(failure.Summary, "check failed") || !subByKey(t, task, "ui").NeedsInput {
				t.Fatalf("wrong blocker: %+v", failure)
			}
		})
	}
}

func markLegacySubmission(t *testing.T, repo string) {
	t.Helper()
	db, err := sql.Open("sqlite", paths.DB(repo))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("ALTER TABLE parents DROP COLUMN submitted_check"); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticLandingProtectsIgnoredFiles(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("notes.txt\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".gitignore")
	git(t, repo, "commit", "-m", "ignore private notes")
	tip := git(t, repo, "rev-parse", "HEAD")
	file := filepath.Join(repo, "notes.txt")
	if err := os.WriteFile(file, []byte("private"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Commands.Work = []string{"sh", "-ec", "echo generated > notes.txt && git add -f notes.txt"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "add generated notes")
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "generated")
	body, err := os.ReadFile(file)
	if err != nil || string(body) != "private" || git(t, repo, "rev-parse", "main") != tip || !task.NeedsInput {
		t.Fatalf("ignored file collision: %q %+v %v", body, task.Parent, err)
	}
}

func TestVerifiedChildrenMergeAutomatically(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	writeRouteConfig(t, repo, "test -s ui.txt")
	git(t, repo, "add", "route.json")
	git(t, repo, "commit", "-m", "add router plan")
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoMerge = true
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--mode", "vibes", notifyPrompt)
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "notification")
	if !task.NeedsInput {
		t.Fatal("plan approval was bypassed")
	}
	run(t, repo, "approve", task.ID)
	run(t, repo, "worker", "--once")
	task = taskNamed(t, snap(t, repo), "notification")
	if task.Status != "complete" || task.LandingCommit != git(t, repo, "rev-parse", "HEAD") || git(t, repo, "status", "--porcelain") != "" {
		t.Fatalf("validated children did not land: %+v", task)
	}
	for _, sub := range task.Subtasks {
		if sub.Status != "complete" {
			t.Fatalf("pending subtask: %+v", sub)
		}
	}
}

func TestAutomaticScheduleConsumesDueTime(t *testing.T) {
	repo := initRepo(t)
	run(t, repo, "schedule", "add", "--branch", "main", "record scheduled note")
	run(t, repo, "worker", "--once")
	run(t, repo, "worker", "--once")
	tasks := snap(t, repo).Tasks
	if len(tasks) != 1 || tasks[0].Status != "complete" {
		t.Fatalf("replayed schedule or missing delivery: %+v", tasks)
	}
}

func TestAutomaticMergeWaitsOnConflict(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	cfg := config.Default()
	cfg.Commands.Work = []string{"sh", "-ec", "echo candidate > README.md"}
	cfg.Commands.Rework = []string{"sh", "-ec", "echo resolved > README.md"}
	cfg.ConflictPolicy = "rework"
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "update readme")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("concurrent change\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "commit", "-am", "local edit")
	tip := git(t, repo, "rev-parse", "HEAD")
	run(t, repo, "worker", "--once")
	state := snap(t, repo)
	task := taskNamed(t, state, "readme")
	if !task.NeedsInput || openInput(t, state, task.ID).Summary != "merge conflict" || git(t, repo, "rev-parse", "HEAD") != tip || git(t, repo, "status", "--porcelain") != "" {
		t.Fatalf("conflicting change landed or disrupted checkout: %+v", task.Parent)
	}
}

func TestAutomaticMergeWaitsForRebase(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "branch", "other", "main")
	git(t, repo, "switch", "main")
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		git(t, repo, "commit", "-am", text)
	}
	write("main edit")
	tip := git(t, repo, "rev-parse", "main")
	run(t, repo, "submit", "make a note")
	git(t, repo, "switch", "other")
	write("other edit")
	git(t, repo, "switch", "main")
	if err := exec.Command("git", "-C", repo, "rebase", "other").Run(); err == nil {
		t.Fatal("expected a rebase conflict")
	}
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "note")
	if !task.NeedsInput || git(t, repo, "rev-parse", "main") != tip {
		t.Fatal("delivery advanced a branch reserved by a rebase")
	}
	git(t, repo, "rebase", "--abort")
	run(t, repo, "worker", "--once")
	if taskNamed(t, snap(t, repo), "note").Status != "complete" || git(t, repo, "branch", "--show-current") != "main" {
		t.Fatal("delivery did not resume")
	}
}

func TestConflictResolutionGetsItsOwnReview(t *testing.T) {
	for _, tc := range []struct {
		name, repair, review string
		pass                 bool
	}{
		{"unresolved markers", "true", "true", false},
		{"lost earlier change", "echo new > README.md", "grep -q previous README.md", false},
		{"both changes", "echo 'previous new' > README.md", `test "$(git rev-parse HEAD)" = "$VIBEQ_COMMIT"
test "$(git rev-parse HEAD^)" = "$VIBEQ_BASE"
case "$VIBEQ_PROMPT" in *"Keep previous wording"*) ;; *) exit 1 ;; esac
grep -q "previous new" README.md`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := initRepo(t)
			cfg := config.Default()
			cfg.ConflictPolicy = "rework"
			cfg.AutoMerge = false
			cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in *previous*) echo previous > README.md;; *) echo new > README.md;; esac`}
			cfg.Commands.Review = []string{"sh", "-ec", `if [ "$VIBEQ_CONFLICT_REVIEW" = 1 ]; then
` + tc.review + "\nfi"}
			cfg.Commands.Rework = []string{"sh", "-ec", tc.repair}
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			for _, title := range []string{"Keep previous wording", "Also add new wording"} {
				run(t, repo, "submit", title)
			}
			run(t, repo, "worker", "--once")
			tasks := snap(t, repo).Tasks
			run(t, repo, "merge", tasks[0].ID)
			run(t, repo, "worker", "--once")
			tip := git(t, repo, "rev-parse", "main")
			run(t, repo, "merge", tasks[1].ID)
			run(t, repo, "worker", "--once")
			after := snap(t, repo)
			got := after.Tasks[1]
			if !tc.pass {
				if !got.NeedsInput || got.Status == "complete" || git(t, repo, "rev-parse", "main") != tip {
					t.Fatalf("bad fix landed: %+v", got.Parent)
				}
				in := openInput(t, after, got.ID)
				if in.Summary != "merge conflict" || !(strings.Contains(in.Evidence, "Conflict review failed") || strings.Contains(in.Evidence, "conflict marker")) {
					t.Fatal(in)
				}
				return
			}
			if got.Status != "complete" || git(t, repo, "show", "main:README.md") != "previous new" {
				t.Fatal(after.Inputs)
			}
			for _, p := range got.Phases {
				if p.Phase == "conflict_review" && p.Status == "passed" && p.CommitID == got.LandingCommit {
					return
				}
			}
			t.Fatal("missing review on repaired revision")
		})
	}
}
