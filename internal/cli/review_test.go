package cli_test

import (
	"database/sql"
	"os"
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
