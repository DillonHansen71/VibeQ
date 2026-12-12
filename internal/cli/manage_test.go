package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
)

func TestManageBeforeWorkPreservesSavedTeamAndRetryKey(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"echo", "Prepare the settings page."}
	cfg.Commands.Work = []string{"sh", "-ec", "exit 23"}
	cfg.Profiles = []config.Profile{{Name: "forms", Harness: "command", Work: []string{"sh", "-ec", "echo original > settings.txt"}}}
	cfg.Commands.Review = []string{"grep", "-q", "original", "settings.txt"}
	cfg.Commands.Acceptance = []string{"test", "-f", "settings.txt"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal(args)
		}
	}
	args := []string{"submit", "--backlog", "--priority", "high", "--from", "Grok Bot", "--request-id", "first", "Improve settings"}
	id := cmd(args...)
	if snap(t, repo).Tasks[0].Priority != "high" {
		t.Fatal(id)
	}
	reject("submit", "--priority", "unknown", "ignored")
	reject("manage", id, "priority")
	reject("manage", id, "assign", "missing")
	cmd("manage", id, "pause")
	reject("start", id)
	reject("manage", id, "resume", "fake")
	cmd("worker", "--once")
	var brief struct{ Status, Priority string }
	if err := json.Unmarshal([]byte(cmd("show", "--wait", "2s", "--json", id)), &brief); err != nil || brief.Status != "paused" || brief.Priority != "high" {
		t.Fatal(err, brief)
	}
	cmd("manage", id, "cancel")
	if got := cmd(args...); got != id || len(snap(t, repo).Tasks) != 1 || snap(t, repo).Tasks[0].Status != "cancelled" {
		t.Fatal(got)
	}
	reject("manage", id, "resume")
	reject("manage", id, "priority", "low")
	cmd("manage", id, "restore")
	cmd("manage", id, "priority", "low")
	cmd("manage", id, "pause")
	cfg.Profiles[0].Work = []string{"sh", "-ec", "echo changed > settings.txt"}
	cfg.AutoMerge = true
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd("manage", id, "assign", "auto")
	if out := cmd("show", id); !strings.Contains(out, "Auto assign") {
		t.Fatal(out)
	}
	cmd("manage", id, "assign", "project")
	cmd("manage", id, "assign", "forms")
	git(t, repo, "switch", "main")
	git(t, repo, "commit", "--allow-empty", "-m", "unrelated")
	base := git(t, repo, "rev-parse", "main")
	cmd("manage", id, "resume")
	cmd("worker", "--once")
	s := snap(t, repo)
	p := s.Tasks[0]
	if p.Profile != "forms" || p.Priority != "low" || p.Status != "merge_pending" || p.BaseCommit != base || len(s.Inbox()) != 1 || p.Requester != "Grok Bot" {
		t.Fatal(p.Parent)
	}
	if got := git(t, repo, "show", p.CandidateCommit+":settings.txt"); got != "original" {
		t.Fatal(got)
	}
	reject("manage", id, "cancel")
	reject("manage", id, "assign", "project")
	reject("manage", id, "pause")
	cmd("accept", s.Inbox()[0].ID)
	cmd("worker", "--once")
	if got := git(t, repo, "show", "main:settings.txt"); got != "original" || cmd(args...) != id || len(snap(t, repo).Tasks) != 1 {
		t.Fatal(got)
	}
}

func TestManageWorkOrderLeavesApprovedMergesAlone(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.ParallelTasks = 1
	cfg.AutoMerge = true
	cfg.Commands.Plan = []string{"echo", "Create a file."}
	cfg.Commands.Work = []string{"sh", "-ec", `printf '%s' "$VIBEQ_TASK_PROMPT" > "$VIBEQ_TASK_PROMPT.txt"`}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"true"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	ordinary := cmd("submit", "ordinary")
	cmd("submit", "--priority", "low", "later")
	cmd("submit", "--priority", "high", "urgent")
	cmd("submit", "--priority", "high", "--after", ordinary, "dependent")
	cmd("worker", "--once")
	s := snap(t, repo)
	if len(s.Tasks) != 4 || len(s.Inbox()) != 0 {
		t.Fatal(s.Inbox())
	}
	var prompts []string
	for _, p := range s.Tasks {
		if p.Status != "complete" {
			t.Fatal(p.Prompt, p.Status)
		}
	}
	// Work starts and merges have independent slots. Verify the actual
	// claim order and that no start jumped an outstanding dependency.
	var page struct {
		Events []struct{ Task, Status, Kind string }
	}
	if err := json.Unmarshal([]byte(cmd("events", "--json", "--limit", "500")), &page); err != nil {
		t.Fatal(err)
	}
	merged := false
	for _, e := range page.Events {
		if e.Kind != "task" {
			continue
		}
		if e.Task == ordinary && e.Status == "complete" {
			merged = true
		}
		if e.Status != "running" {
			continue
		}
		for _, p := range s.Tasks {
			if p.ID == e.Task {
				if p.Prompt == "dependent" && !merged {
					t.Fatal("skipped dependency")
				}
				prompts = append(prompts, p.Prompt)
			}
		}
	}
	if len(prompts) != 4 || prompts[0] != "urgent" || prompts[1] != "ordinary" {
		t.Fatal(prompts)
	}
}
