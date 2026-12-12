package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestOrderIndependentRequestsAgainstFreshCode(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"sh", "-ec", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_TASK_PROMPT" in
	API*) echo persistence > data ;;
	Design*) echo layout > design ;;
	Screen*) test -s data && test -s design; cat data design > screen ;;
	Other*) echo other > other ;;
	*) exit 7 ;;
esac`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal("accepted", args)
		}
	}
	api := cmd("submit", "--backlog", "API")
	design := cmd("submit", "Design")
	reject("submit", "--after", "missing", "--from", "Bot", "--request-id", "7", "Screen")
	screen := cmd("submit", "--after", api, "--after", design, "--from", "Bot", "--request-id", "7", "Screen")
	if got := cmd("submit", "--after", design+","+api, "--from", "Bot", "--request-id", "7", "Screen"); got != screen {
		t.Fatal(got)
	}
	reject("submit", "--after", api, "--from", "Bot", "--request-id", "7", "Screen")
	reject("after", api, screen)
	other := cmd("submit", "Other")
	once := func() { run(t, repo, "worker", "--once") }
	once()
	state := func() store.Task { return taskNamed(t, snap(t, repo), "Screen") }
	if task := state(); task.Status != "queued" || task.Routed || task.Progress() != "Waiting for 2 requests" || len(task.Phases) != 0 {
		t.Fatal(task.Parent)
	}
	var queue []store.DeliveryItem
	if err := json.Unmarshal([]byte(cmd("queue", "--json")), &queue); err != nil || len(queue) != 4 {
		t.Fatal(err, queue)
	}
	if out := cmd("show", screen); !strings.Contains(out, "After "+api) || !strings.Contains(out, "After "+design) {
		t.Fatal(out)
	}
	if out := cmd("queue"); !strings.Contains(out, "Waiting for") || !strings.Contains(out, "Design") {
		t.Fatal(out)
	}
	run(t, repo, "merge", other)
	run(t, repo, "merge", design)
	once()
	if got := state().Progress(); got != "Waiting for API" {
		t.Fatal(got)
	}
	run(t, repo, "start", api)
	once()
	d := snap(t, repo).Inbox()
	if len(d) != 1 || d[0].ParentID != api || len(d[0].Unblocks) != 1 || d[0].Unblocks[0] != "Screen" {
		t.Fatal(d)
	}
	run(t, repo, "accept", d[0].ID)
	once()
	s := state()
	if s.Status != "merge_pending" || s.BaseCommit != git(t, repo, "rev-parse", "main") || git(t, repo, "show", s.CandidateCommit+":screen") != "persistence\nlayout" {
		t.Fatal(s.Parent)
	}
	reject("after", screen, "--clear")
	run(t, repo, "merge", screen)
	once()
	if state().Status != "complete" {
		t.Fatal(state().Parent)
	}
}

func TestDependencyRejectsRewrittenHistory(t *testing.T) {
	repo := initRepo(t)
	base := git(t, repo, "rev-parse", "main")
	cfg := config.Default()
	cfg.AutoMerge = true
	cfg.Commands.Plan = []string{"sh", "-ec", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", "echo saved > feature"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	api := commandOutput(t, repo, "submit", "Storage")
	run(t, repo, "worker", "--once")
	landing := git(t, repo, "rev-parse", "main")
	if landing == base {
		t.Fatal("storage did not land")
	}
	git(t, repo, "update-ref", "refs/heads/main", base, landing)
	id := commandOutput(t, repo, "submit", "--after", api, "Screen")
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "Screen")
	if task.Routed || !task.NeedsInput || task.CandidateCommit != "" {
		t.Fatal(task.Parent)
	}
	git(t, repo, "update-ref", "refs/heads/main", landing, base)
	run(t, repo, "retry", id)
	run(t, repo, "worker", "--once")
	if updated := taskNamed(t, snap(t, repo), "Screen"); updated.BaseCommit != landing {
		t.Fatal(updated.Parent)
	}
}

func TestTaskCanWaitForVerifiedGitHubMergeAcrossRequests(t *testing.T) {
	repo, remote, id, _, _ := openHostedPR(t, "review")
	first := snap(t, repo).Tasks[0]
	if first.Status != "published" {
		t.Fatal(first.Parent)
	}
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-ec", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", "test -s palette; echo icon > icons"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	second := cmd("submit", "--branch", "main", "--deliver", "github", "--after", id, "Display icons")
	cmd("worker", "--once")
	if task := taskNamed(t, snap(t, repo), "Display icons"); task.Status != "queued" || task.Routed {
		t.Fatal(task.Parent)
	}
	hostMarker(t, remote, "1.merged", first.CandidateCommit)
	cmd("pr", "sync", id)
	cmd("worker", "--once")
	if task := taskNamed(t, snap(t, repo), "Display icons"); task.Status != "queued" || task.Routed {
		t.Fatal(task.Parent)
	}
	git(t, remote, "update-ref", "refs/heads/main", first.CandidateCommit)
	cmd("verify", snap(t, repo).Inbox()[0].ID)
	cmd("worker", "--once")
	s := snap(t, repo)
	d := s.Inbox()
	task := taskNamed(t, s, "Display icons")
	if task.BaseCommit != first.CandidateCommit || len(d) != 1 || d[0].Kind != "publish" || d[0].ParentID != second {
		t.Fatal(task.Parent, d)
	}
}
