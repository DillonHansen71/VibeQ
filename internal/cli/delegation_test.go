package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func commandOutput(t *testing.T, repo string, args ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = old; file.Close() }()
	run(t, repo, args...)
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(bytes))
}

func TestDelegateFromBotToLocalMerge(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"sh", "-ec", `
case "$VIBEQ_PLAN_KIND" in
  discussion)
    case "$(cat)" in
    *"Keep saved schedules"*) echo '{"message":"Ready to preserve existing schedules?","action":"approve_plan","proposal":"Keep saved schedules and check weekly email."}' ;;
    *) echo '{"message":"Which schedules should stay?"}' ;;
    esac ;;
  *) echo 'Update email preferences.' ;;
esac`}
	cfg.Commands.Work = []string{"sh", "-ec", `echo weekly > schedule; echo "VIBEQ_SUMMARY=Added weekly email."
echo 'VIBEQ_TRY=Choose weekly and reopen the settings.'
echo 'VIBEQ_NOTE=Confirm the delivery time.'`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", "grep -q weekly schedule"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatalf("unexpected success %v", args)
		}
	}
	args := []string{"submit", "--from", "Grok Bot", "--request-id", "conversation-42", "--mode", "vibes", "--backlog", "Weekly email"}
	id := cmd(args...)
	if cmd(args...) != id || len(snap(t, repo).Tasks) != 1 {
		t.Fatal("duplicate request")
	}
	reject("submit", "--from", "Grok Bot", "--request-id", "conversation-42", "Wrong request")
	reject("submit", "--request-id", "missing-sender", "A task")
	cmd("start", id)
	reject("start", id)
	cmd("worker", "--once")
	getDecision := func(kind string) store.Decision {
		t.Helper()
		var items []store.Decision
		if err := json.Unmarshal([]byte(cmd("inbox", "--json")), &items); err != nil || len(items) != 1 || items[0].Kind != kind || items[0].ParentID != id {
			t.Fatalf("expected %s, got %+v %v", kind, items, err)
		}
		return items[0]
	}
	d := getDecision("plan")
	if d.Requester != "Grok Bot" || !strings.Contains(d.Message, "Which schedules") {
		t.Fatal(d)
	}
	reject("accept", d.ID)
	cmd("reply", d.ID, "Keep saved schedules")
	if raw := cmd("show", "--json", id); !strings.Contains(raw, "Waiting for assistant") {
		t.Fatal(raw)
	}
	if v := cmd("inbox", "--json"); v != "[]" {
		t.Fatal(v)
	}
	cmd("worker", "--once")
	d2 := getDecision("plan")
	reject("reply", d.ID, "Too late")
	reject("accept", d.ID)
	if d2.ID == d.ID || d2.Action != "approve_plan" || d2.Proposal == "" {
		t.Fatal(d2)
	}
	cmd("accept", d2.ID)
	reject("accept", d2.ID)
	cmd("worker", "--once")
	d = getDecision("merge")
	reject("reply", d.ID, "Yes")
	if brief := cmd("show", "--json", "--wait", "2s", id); !strings.Contains(brief, d.ID) || strings.Contains(brief, "config_snapshot") {
		t.Fatal(brief)
	}
	cmd("accept", d.ID)
	reject("accept", d.ID)
	cmd("worker", "--once")
	var brief struct {
		Status, Progress, Requester string
		Outcomes, Files             []string
		Guidance                    []store.Guidance
		Checks                      []store.CheckResult
		Decisions                   []store.Decision
	}
	raw := cmd("show", "--json", id)
	if err := json.Unmarshal([]byte(raw), &brief); err != nil {
		t.Fatal(err)
	}
	if len(brief.Guidance) != 1 || brief.Guidance[0].Try != "Choose weekly and reopen the settings." || brief.Guidance[0].Note != "Confirm the delivery time." {
		t.Fatal(raw)
	}
	if report := cmd("show", id); !strings.Contains(report, "Try it · Choose weekly") || !strings.Contains(report, "Note · Confirm") || !strings.Contains(report, "project check") {
		t.Fatal(report)
	}
	if len(brief.Files) != 1 || brief.Files[0] != "Added schedule" || brief.Status != "complete" || brief.Progress != "Merged locally" || brief.Requester != "Grok Bot" || len(brief.Outcomes) != 1 || brief.Outcomes[0] != "Added weekly email." || len(brief.Checks) != 3 || len(brief.Decisions) != 0 {
		t.Fatal(raw)
	}
	for _, c := range brief.Checks {
		if c.Status != "passed" || c.Commit == "" {
			t.Fatal(raw)
		}
	}
	if cmd(args...) != id || len(snap(t, repo).Tasks) != 1 {
		t.Fatal("late duplicate")
	}
	reject("show", "unknown")
	reject("show", "--wait", "-1s", id)
}

func TestResumeActivityFromAnotherProcess(t *testing.T) {
	repo := initRepo(t)
	run := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := run("submit", "--backlog", "--from", "Grok Bot", "Fresh labels")
	run("submit", "--backlog", "Unrelated")
	page := func(after string) store.EventPage {
		t.Helper()
		out := run("events", "--json", "--from", "Grok Bot", "--after", after, "--wait", "12ms")
		var p store.EventPage
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err, out)
		}
		for _, e := range p.Events {
			if e.Task != id {
				t.Fatal(e)
			}
		}
		return p
	}
	first := page("0")
	if len(first.Events) != 1 || first.Events[0].Status != "backlog" || first.HasMore || first.Cursor != 1 {
		t.Fatal(first)
	}
	if empty := page("1"); len(empty.Events) != 0 || empty.Cursor != 1 {
		t.Fatal(empty)
	}
	run("start", id)
	run("worker", "--once")
	next := page("1")
	if len(next.Events) < 3 || next.Events[0].Status != "queued" || next.Events[0].Sequence <= 2 || next.HasMore {
		t.Fatal(next)
	}
	if !strings.Contains(run("events", "--limit", "1", id), "--after 1") {
		t.Fatal("missing next cursor")
	}
}
