package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestAlreadyAppliedEditStillRunsItsChecks(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	cfg := config.Default()
	cfg.ConflictPolicy = "rework"
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", "echo proposed > README.md"}
	cfg.Commands.Rework = []string{"sh", "-ec", "echo bogus-repair > README.md"}
	cfg.Commands.Acceptance = []string{"sh", "-ec", "grep -q proposed README.md"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	id := commandOutput(t, repo, "submit", "Improve the introduction")
	run(t, repo, "worker", "--once")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("proposed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "commit", "-am", "concurrent identical edit")
	git(t, repo, "commit", "--allow-empty", "-m", "other work")
	tip := git(t, repo, "rev-parse", "HEAD")
	run(t, repo, "merge", id)
	run(t, repo, "worker", "--once")
	task := snap(t, repo).Tasks[0]
	if task.Status != "complete" || task.NeedsInput || git(t, repo, "rev-parse", "HEAD") != tip || git(t, repo, "show", "main:README.md") != "proposed" || task.LandingCommit != tip {
		t.Fatal(task.Parent)
	}
	if got := passedCommit(t, task, "merge_acceptance"); got != tip {
		t.Fatal(got)
	}
	for _, p := range task.Phases {
		if p.Phase == "rework" {
			t.Fatal("ran repair on identical edit")
		}
	}
}

func conflictPair(t *testing.T, policy string) (repo, first, second string) {
	t.Helper()
	repo = initRepo(t)
	git(t, repo, "switch", "main")
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.ConflictPolicy = policy
	cfg.Commands.Plan = []string{"sh", "-ec", `case "$VIBEQ_PLAN_KIND" in
discussion) echo '{"message":"Can we keep both?","action":"resolve_conflict","proposal":"Keep both options."}' ;;
*) echo 'Edit the supported choices' ;;
esac`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_TASK_PROMPT" in
"Offer weekly"*) echo weekly > README.md ;;
"Offer daily"*) echo daily > README.md ;;
*) echo help > help.md ;;
esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `
test "$VIBEQ_CONFLICT_FIX" = 1
grep -q '^<<<<<<<' README.md
case "$VIBEQ_PROMPT" in *"Offer weekly"*) ;; *) exit 4 ;; esac
case "$VIBEQ_PROMPT" in
 *"keep markers"*) : ;;
 *"drop weekly"*) echo 'daily only' > README.md ;;
 *"daily first"*) echo 'daily, weekly' > README.md ;;
 *) echo 'weekly, daily' > README.md ;;
esac
echo 'VIBEQ_SUMMARY=Kept the weekly option and added daily.'
`}
	cfg.Commands.Review = []string{"sh", "-ec", `if test "$VIBEQ_CONFLICT_REVIEW" = 1; then
test "$(git rev-parse HEAD)" = "$VIBEQ_COMMIT"
test "$(git rev-parse HEAD^)" = "$VIBEQ_BASE"
fi`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	first = commandOutput(t, repo, "submit", "--check", "grep -q weekly README.md", "Offer weekly")
	second = commandOutput(t, repo, "submit", "--check", "grep -q daily README.md", "Offer daily")
	run(t, repo, "worker", "--once")
	run(t, repo, "merge", first)
	run(t, repo, "worker", "--once")
	return
}

func TestProposeAConflictFixProtectsBothRequests(t *testing.T) {
	repo, first, second := conflictPair(t, "propose")
	work := func() { run(t, repo, "worker", "--once") }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal("unexpected success", args)
		}
	}
	question := func() store.Decision {
		t.Helper()
		snap := snap(t, repo)
		for _, d := range snap.Inbox() {
			if d.ParentID == second && d.Kind == "conflict" {
				return d
			}
		}
		t.Fatalf("no conflict for %s, %+v", second, snap.Inbox())
		return store.Decision{}
	}
	// The latest commit is deliberately unrelated to the conflict.
	if err := os.WriteFile(filepath.Join(repo, "unrelated"), []byte("kept\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "unrelated")
	git(t, repo, "commit", "-m", "another file")
	tip := git(t, repo, "rev-parse", "main")
	run(t, repo, "merge", second)
	work()
	d := question()
	c := d.Conflict
	if c == nil || c.Target != tip || len(c.Paths) != 1 || c.Paths[0] != "README.md" || len(c.Previous) != 1 || c.Previous[0].Task != first || !c.Previous[0].Checked ||
		c.Resolution == "" || d.Action != "apply_fix" || !strings.Contains(d.Proposal, "Kept the weekly") {
		t.Fatalf("first decision: %+v info=%+v input=%+v", d, c, snap(t, repo).Inputs)
	}
	if git(t, repo, "rev-parse", "HEAD") != tip || git(t, repo, "status", "--porcelain") != "" {
		t.Fatal("proposal changed the current checkout")
	}
	diff := commandOutput(t, repo, "diff", d.ID)
	for _, text := range []string{"Proposed fix", "Original request", "Changes already on the branch", "+weekly, daily", "+weekly", "+daily"} {
		if !strings.Contains(diff, text) {
			t.Fatal(diff)
		}
	}
	run(t, repo, "reply", d.ID, "Try to drop weekly")
	reject("accept", d.ID)
	work()
	invalid := question()
	if invalid.Conflict.Resolution != "" || invalid.Action != "" || !strings.Contains(invalid.Message, "earlier request") {
		t.Fatalf("offered a regression: %+v %+v", invalid, snap(t, repo).Inputs)
	}
	reject("accept", invalid.ID)
	reject("retry", second)
	run(t, repo, "propose", invalid.ID, "Put daily first and preserve weekly")
	work()
	updated := question()
	if updated.Action != "apply_fix" || updated.Candidate == c.Resolution || git(t, repo, "show", updated.Candidate+":README.md") != "daily, weekly" {
		t.Fatal(updated)
	}
	if git(t, repo, "show", c.Resolution+":README.md") != "weekly, daily" {
		t.Fatal("lost the old proposal")
	}
	git(t, repo, "commit", "--allow-empty", "-m", "another update before approval")
	for _, args := range [][]string{{"inbox", "--json"}, {"show", "--json", second}, {"queue", "--json"}} {
		out := commandOutput(t, repo, args...)
		if !strings.Contains(out, updated.ID) || !(strings.Contains(out, "propose_fix") || strings.Contains(out, "Refresh fix")) {
			t.Fatal(out)
		}
	}
	reject("accept", updated.ID)
	run(t, repo, "propose", updated.ID)
	work()
	old := updated
	updated = question()
	if updated.ID == old.ID || updated.Action != "apply_fix" || git(t, repo, "show", updated.Candidate+":README.md") != "daily, weekly" {
		t.Fatal("lost previous instructions", updated)
	}
	reject("accept", old.ID)
	run(t, repo, "accept", updated.ID)
	reject("accept", updated.ID)
	// Simulate another user moving the target after approval.
	git(t, repo, "commit", "--allow-empty", "-m", "concurrent movement")
	tip = git(t, repo, "rev-parse", "HEAD")
	work()
	stale := question()
	if stale.Conflict.Resolution != "" || !strings.Contains(stale.Message, "changed after approval") || git(t, repo, "rev-parse", "main") != tip {
		t.Fatal(stale)
	}
	reject("accept", updated.ID)
	run(t, repo, "propose", stale.ID, "Put daily first and preserve weekly")
	work()
	final := question()
	if final.Action != "apply_fix" || final.Conflict.Target != tip || final.Candidate == updated.Candidate {
		t.Fatal(final)
	}
	run(t, repo, "accept", final.ID)
	work()
	got := snap(t, repo)
	task := taskNamed(t, got, "Offer daily")
	if out := task.Outcomes(); len(out) != 1 || !strings.Contains(out[0], "Kept the weekly") {
		t.Fatalf("wrong summary after accepting the fix: %v", out)
	}
	if len(got.Inbox()) != 0 || task.Status != "complete" || task.LandingCommit != final.Candidate || git(t, repo, "show", "main:README.md") != "daily, weekly" ||
		git(t, repo, "show", "main:unrelated") != "kept" || git(t, repo, "status", "--porcelain") != "" {
		t.Fatal(got.Inbox(), task.Parent)
	}
	for _, phase := range []string{"conflict_fix", "conflict_review", "conflict_previous", "conflict_check", "merge_acceptance"} {
		if passedCommit(t, task, phase) != final.Candidate {
			t.Fatal("wrong checked revision", phase)
		}
	}
}

func TestPartConflictCheckDoesNotBlockAnotherLanding(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	gates := t.TempDir()
	t.Setenv("VIBEQ_TEST_GATES", gates)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.ConflictPolicy = "propose"
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Route = []string{"sh", "-c", `echo '{"deliverables":[
 {"key":"design","prompt":"Design","check":"test -s design"},
 {"key":"options","prompt":"Offer daily","check":"grep -q daily README.md"}
 ],"parent_check":"grep -q weekly README.md && test -s design"}'`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in
 Design*) echo design > design ;;
 "Offer daily"*) echo daily > README.md ;;
 *) echo unrelated > unrelated ;;
esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `
test "$VIBEQ_CONFLICT_FIX" = 1
case "$VIBEQ_PROMPT" in "Offer daily"*) ;; *) exit 8 ;; esac
touch "$VIBEQ_TEST_GATES/proposing"
while ! test -e "$VIBEQ_TEST_GATES/go"; do sleep .03; done
case "$VIBEQ_PROMPT" in
 *"forget weekly"*) echo daily > README.md ;;
 *"forget monthly"*) echo 'weekly daily' > README.md ;;
 *) echo 'weekly daily monthly' > README.md ;;
esac
echo 'VIBEQ_SUMMARY=All three choices are available.'`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	id := commandOutput(t, repo, "submit", "--check", "grep -q monthly README.md", "Change choices")
	cfg.Commands.Route = nil
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	unrelated := commandOutput(t, repo, "submit", "--check", "test -s unrelated", "Separate request")
	once := func() { run(t, repo, "worker", "--once") }
	once()
	task := func() store.Task { return taskNamed(t, snap(t, repo), "Change choices") }
	design := subByKey(t, task(), "design")
	options := subByKey(t, task(), "options")
	run(t, repo, "merge", design.ID)
	once()
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("weekly\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "commit", "-am", "Offer weekly")
	run(t, repo, "merge", options.ID)
	_, finish := startQueue(t, repo)
	awaitCondition(t, "private conflict repair", func() bool { return hasGate(gates, "proposing") })
	if got := snap(t, repo).Inbox(); len(got) != 1 || got[0].ParentID != unrelated {
		t.Fatalf("while preparing a proposal: %+v", got)
	}
	run(t, repo, "merge", unrelated)
	awaitCondition(t, "merge unrelated work while proposing", func() bool {
		return taskNamed(t, snap(t, repo), "Separate request").Status == "complete"
	})
	signalGate(t, gates, "go")
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	decision := func() store.Decision {
		t.Helper()
		s := snap(t, repo)
		for _, d := range s.Inbox() {
			if d.ParentID == id && d.SubtaskKey == "options" && d.Kind == "conflict" {
				return d
			}
		}
		t.Fatalf("missing conflict: %+v", s.Inbox())
		return store.Decision{}
	}
	d := decision()
	if d.Action != "" || !strings.Contains(d.Message, "changed while") {
		t.Fatal(d)
	}
	for _, guidance := range []string{"Please forget weekly", "Please forget monthly"} {
		run(t, repo, "propose", d.ID, guidance)
		once()
		d = decision()
		if d.Action != "" || !strings.Contains(d.Message, "failed this request") {
			t.Fatalf("wanted failed project check: %+v", d)
		}
	}
	run(t, repo, "propose", d.ID, "Include all three")
	once()
	d = decision()
	if d.Action != "apply_fix" {
		t.Fatalf("could not approve: %+v", d)
	}
	run(t, repo, "accept", d.ID)
	once()
	result := task()
	part := subByKey(t, result, "options")
	if result.Status != "complete" || part.LandingCommit != d.Candidate || git(t, repo, "show", "main:README.md") != "weekly daily monthly" || git(t, repo, "show", "main:unrelated") != "unrelated" {
		t.Fatal(result.Parent, part.Status)
	}
	for _, phase := range []string{"conflict_parent", "conflict_submitted", "conflict_check", "conflict_review", "merge_acceptance"} {
		check := store.Task{Phases: part.Phases}
		if passedCommit(t, check, phase) != d.Candidate {
			t.Fatal("wrong checked revision", phase)
		}
	}
}

func TestProposedConflictFixCannotLeaveMarkers(t *testing.T) {
	repo, _, id := conflictPair(t, "needs_input")
	run(t, repo, "merge", id)
	run(t, repo, "worker", "--once")
	d := snap(t, repo).Inbox()[0]
	run(t, repo, "propose", d.ID, "Please keep markers")
	run(t, repo, "worker", "--once")
	s := snap(t, repo)
	d = s.Inbox()[0]
	if d.Action != "" || d.Conflict == nil || d.Conflict.Resolution != "" || !strings.Contains(d.Message, "still has conflicts") {
		t.Fatalf("unexpected proposal: %+v", d)
	}
	task := taskNamed(t, s, "Offer daily")
	attempts := 0
	for _, p := range task.Phases {
		switch p.Phase {
		case "conflict_fix":
			attempts++
			if p.Status != "failed" {
				t.Fatalf("invalid repair marked %s", p.Status)
			}
		case "conflict_check", "conflict_review":
			t.Fatalf("continued checking unresolved markers: %+v", p)
		}
	}
	if attempts != 1 || len(task.Outcomes()) != 0 || git(t, repo, "show", "main:README.md") != "weekly" {
		t.Fatal(task.Outcomes(), attempts)
	}
}

func TestVerificationStaysOnTheCandidate(t *testing.T) {
	for _, tc := range []struct {
		phase, script string
		pass          bool
	}{
		{"model_review", "git checkout --detach HEAD^", false},
		{"acceptance", "git checkout --detach HEAD^", false},
		{"acceptance", "echo temporary > README.md", false},
		{"acceptance", "echo report > test-results.txt", true},
	} {
		t.Run(tc.phase+"-"+tc.script, func(t *testing.T) {
			repo := initRepo(t)
			git(t, repo, "switch", "main")
			start := git(t, repo, "rev-parse", "main")
			cfg := config.Default()
			cfg.RetryLimit = 0
			cfg.AutoMerge = true
			cfg.Commands.Plan = []string{"sh", "-c", `if test "$VIBEQ_PLAN_KIND" = discussion; then echo '{"message":"Check changes to the project."}';else echo plan;fi`}
			cfg.Commands.Work = []string{"sh", "-c", "echo complete > README.md"}
			if tc.phase == "model_review" {
				cfg.Commands.Review = []string{"sh", "-ec", tc.script}
			} else {
				cfg.Commands.Acceptance = []string{"sh", "-ec", tc.script}
			}
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			run(t, repo, "submit", "Edit the notes")
			run(t, repo, "worker", "--once")
			task := snap(t, repo).Tasks[0]
			if tc.pass {
				if task.Status != "complete" || git(t, repo, "show", "main:README.md") != "complete" || git(t, repo, "status", "--porcelain") != "" {
					t.Fatal(task.Status)
				}
				return
			}
			if !task.NeedsInput || git(t, repo, "rev-parse", "main") != start {
				t.Fatal(task.Status)
			}
			for _, p := range task.Phases {
				if p.Phase == tc.phase && p.Status == "failed" && strings.Contains(p.Evidence, "changed during verification") {
					return
				}
			}
			t.Fatalf("no failure recorded for %s: %+v", tc.phase, task.Phases)
		})
	}
}
