package cli_test

import (
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestRequestChangesPreservesOriginalAndRequiresNewApproval(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"echo", "Add weekly emails"}
	cfg.Commands.Work = []string{"sh", "-ec", `echo weekly > schedule
echo 'VIBEQ_SUMMARY=Added weekly.'`}
	cfg.Commands.Rework = []string{"sh", "-ec", `grep -q weekly schedule
case "$VIBEQ_REVISION" in
 "Do nothing") exit 0 ;;
 "Fail review") echo wrong > revision ;;
 "Fail check") echo invalid > revision ;;
 "Add daily") echo daily > revision ;;
 *) exit 7 ;;
esac
echo "VIBEQ_SUMMARY=Added $(cat revision)."
echo 'VIBEQ_TRY=Switch between weekly and daily.'`}
	cfg.Commands.Review = []string{"sh", "-ec", `if test -f revision;then
test "$VIBEQ_REVISION" != "" && ! grep -q wrong revision
fi`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `grep -q weekly schedule
if test -f revision;then grep -q daily revision;fi`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatalf("accepted %s", args)
		}
	}
	base := git(t, repo, "rev-parse", "main")
	id := cmd("submit", "--branch", "main", "Add weekly email")
	cmd("worker", "--once")
	current := func() store.Decision {
		t.Helper()
		d := snap(t, repo).Inbox()
		if len(d) != 1 || d[0].Kind != "merge" || d[0].Candidate == "" {
			t.Fatal(d, snap(t, repo).Tasks[0].Status)
		}
		return d[0]
	}
	d := current()
	first := d
	reject("request-changes", d.ID, "")
	for _, message := range []string{"Do nothing", "Fail review", "Fail check", "Add daily"} {
		old := d
		cmd("request-changes", d.ID, message)
		reject("request-changes", d.ID, message)
		reject("accept", d.ID)
		reject("merge", id)
		reject("retry", id)
		if got := snap(t, repo); len(got.Inbox()) != 0 || got.Tasks[0].Progress() != "Revising" {
			t.Fatal(got.Inbox(), got.Tasks[0].Progress())
		}
		cmd("worker", "--once")
		d = current()
		task := snap(t, repo).Tasks[0]
		if d.ID == old.ID || git(t, repo, "rev-parse", "main") != base || task.MergeRequested {
			t.Fatal(d, old)
		}
		reject("accept", old.ID)
		if message != "Add daily" {
			if d.Candidate != first.Candidate || !strings.Contains(d.Message, "previous version") || len(task.Outcomes()) != 1 || task.Outcomes()[0] != "Added weekly." || len(task.Guidance()) != 0 {
				t.Fatal(d, task.Phases, task.Outcomes(), task.Guidance())
			}
		}
		for _, c := range task.Checks() {
			if c.Commit != d.Candidate || c.Status != "passed" {
				t.Fatal(d, c)
			}
		}
	}
	if d.Candidate == first.Candidate || !strings.Contains(d.Message, "Revised after feedback") || git(t, repo, "show", d.Candidate+":revision") != "daily" {
		t.Fatal(d)
	}
	if got := cmd("history", "--area", "decisions", "Add daily"); !strings.Contains(got, id) {
		t.Fatal(got)
	}
	if got := cmd("show", id); !strings.Contains(got, "Added daily.") || !strings.Contains(got, "Switch between weekly") || strings.Contains(got, "Added invalid.") {
		t.Fatal(got)
	}
	cmd("accept", d.ID)
	reject("request-changes", d.ID, "Edit again")
	cmd("worker", "--once")
	if git(t, repo, "show", "main:revision") != "daily" || git(t, repo, "show", "main:schedule") != "weekly" || len(snap(t, repo).Inbox()) != 0 {
		t.Fatal("new version did not land")
	}
}

func TestLocalRevisionOnlyTouchesTheSelectedPart(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"echo", "Two files"}
	cfg.Commands.Route = []string{"echo", `{"deliverables":[{"key":"weekly","profile":"default","prompt":"weekly","check":"grep -q weekly weekly"},{"key":"intro","profile":"default","prompt":"intro","check":"grep -q intro intro"}],"parent_check":"test -s weekly && test -s intro"}`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in weekly*) echo weekly > weekly;;intro*)echo intro > intro;;*)exit 4;;esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `test "$VIBEQ_REVISION" = "Keep daily"
test "$VIBEQ_TASK_PROMPT" = "weekly"
echo daily >> weekly
echo 'VIBEQ_SUMMARY=Kept both.'`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	cmd("submit", "--branch", "main", "Add weekly and intro")
	cmd("worker", "--once")
	var weekly, intro store.Decision
	for _, d := range snap(t, repo).Inbox() {
		if d.SubtaskKey == "weekly" {
			weekly = d
		}
		if d.SubtaskKey == "intro" {
			intro = d
		}
	}
	if weekly.ID == "" || intro.ID == "" {
		t.Fatal(snap(t, repo).Inbox(), snap(t, repo).Tasks[0].Phases)
	}
	cmd("request-changes", weekly.ID, "Keep daily")
	if pending := snap(t, repo).Inbox(); len(pending) != 1 || pending[0].ID != intro.ID {
		t.Fatal(pending)
	}
	cmd("accept", intro.ID)
	cmd("worker", "--once")
	next := snap(t, repo).Inbox()
	if len(next) != 1 || next[0].SubtaskID != weekly.SubtaskID || next[0].Candidate == weekly.Candidate {
		t.Fatal(next, snap(t, repo).Tasks[0].Subtasks)
	}
	if git(t, repo, "show", "main:intro") != "intro" {
		t.Fatal("unrelated edit failed")
	}
	cmd("accept", next[0].ID)
	cmd("worker", "--once")
	task := snap(t, repo).Tasks[0]
	if task.Status != "complete" || git(t, repo, "show", "main:weekly") != "weekly\ndaily" || git(t, repo, "show", "main:intro") != "intro" {
		t.Fatal(task)
	}
}
