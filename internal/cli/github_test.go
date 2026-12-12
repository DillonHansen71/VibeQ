package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/testutil"
)

func hostMarker(t *testing.T, remote, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(remote, "fixture", name), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPublishApprovalRecoveryAndVerification(t *testing.T) {
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	base := git(t, repo, "rev-parse", "main")
	cfg := config.Default()
	cfg.Remote = config.Remote{URL: "origin", Push: true, PR: true}
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", `echo theme > colors
echo 'VIBEQ_SUMMARY=Added the theme.'`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", "grep -q theme colors"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal("accepted unsafe action", args)
		}
	}
	reject("submit", "--deliver", "unknown", "test")
	id := cmd("submit", "--deliver", "github", "--branch", "main", "Private request text")
	cmd("worker", "--once")
	tasks := func() store.Task {
		t.Helper()
		s := snap(t, repo)
		if len(s.Tasks) != 1 || len(s.Merges) != 0 || len(s.PRs) != 0 {
			t.Fatalf("unexpected local state: %+v", s)
		}
		if git(t, repo, "rev-parse", "main") != base {
			t.Fatal("moved local target")
		}
		return s.Tasks[0]
	}
	task := tasks()
	if task.Status != "review" || task.Progress() != "Approve PR" || len(task.Publications) != 1 {
		t.Fatal(task)
	}
	if task.Publications[0].Candidate != passedCommit(t, task, "model_review") || task.CandidateCommit != passedCommit(t, task, "acceptance") {
		t.Fatal("wrong candidate")
	}
	if refs := git(t, remote, "for-each-ref", "refs/heads/vibeq"); refs != "" {
		t.Fatal("published before approval", refs)
	}
	d := snap(t, repo).Inbox()[0]
	reject("merge", id)
	reject("accept", d.ID)
	reject("reply", d.ID, "Yes")
	if d.Kind != "publish" || d.Project != "fixture/project" {
		t.Fatal(d)
	}
	hostMarker(t, remote, "drop-response", "1")
	cmd("publish", d.ID)
	reject("publish", d.ID)
	cmd("worker", "--once")
	if got := tasks(); got.Progress() != "Publish failed" || got.Publications[0].State != "failed" {
		t.Fatal(got)
	}
	if git(t, remote, "rev-parse", "main") != base || git(t, remote, "rev-parse", "vibeq/"+id) != task.CandidateCommit {
		t.Fatal("wrong remote branch")
	}
	if err := os.Remove(filepath.Join(remote, "fixture", "drop-response")); err != nil {
		t.Fatal(err)
	}
	next := snap(t, repo).Inbox()[0]
	reject("publish", d.ID)
	cmd("publish", next.ID)
	cmd("worker", "--once")
	got := tasks()
	if got.Status != "review" || len(got.Reviews) != 1 || got.Reviews[0].GitHub == nil || got.Reviews[0].GitHub.Number != 1 {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(remote, "fixture", "2.request")); !os.IsNotExist(err) {
		t.Fatal("duplicate publication")
	}
	body, err := os.ReadFile(filepath.Join(remote, "fixture", "1.request"))
	if err != nil || strings.Contains(string(body), "Private") || !strings.Contains(string(body), "Update colors") {
		t.Fatal(err, string(body))
	}
	// A provider can report a merge before the corresponding Git ref
	// is available. The task must remain open until both agree.
	hostMarker(t, remote, "1.merged", task.CandidateCommit)
	cmd("pr", "sync", id)
	cmd("worker", "--once")
	got = tasks()
	if got.Status == "complete" || got.Progress() != "Verify merge" {
		t.Fatal(got)
	}
	verify := snap(t, repo).Inbox()[0]
	reject("publish", verify.ID)
	reject("accept", verify.ID)
	git(t, remote, "update-ref", "refs/heads/main", task.CandidateCommit, base)
	cmd("verify", verify.ID)
	cmd("worker", "--once")
	got = tasks()
	if got.Status != "complete" || got.Progress() != "Merged on GitHub" || got.LandingCommit != "" || len(got.Checks()) != 3 {
		t.Fatal(got)
	}
	var result struct {
		Progress     string
		Landing      string `json:"landing_commit"`
		Publications []store.Publication
	}
	if err := json.Unmarshal([]byte(cmd("show", "--json", "--wait", "1s", id)), &result); err != nil || result.Progress != "Merged on GitHub" || result.Landing != "" || len(result.Publications) != 1 {
		t.Fatal(result, err)
	}
}

func TestGitHubDependenciesUseMergedCode(t *testing.T) {
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Route = []string{"sh", "-c", `echo '{"deliverables":[
 {"key":"api","prompt":"API","check":"test -s api"},
 {"key":"web","prompt":"WEB","depends_on":["api"],"check":"test -s web"},
 {"key":"docs","prompt":"DOCS","check":"test -s help"}
 ],"parent_check":"test -s api && test -s web && test -s help"}'`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in
 API*) echo api > api ;;
 WEB*) test -s api; echo web > web ;;
 DOCS*) echo docs > help ;;
esac`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := cmd("submit", "--deliver", "review", "--branch", "main", "--check", "test -s web", "Settings")
	cmd("worker", "--once")
	state := func() store.Task { return snap(t, repo).Tasks[0] }
	gate := func(key string) {
		t.Helper()
		for _, d := range snap(t, repo).Inbox() {
			if d.SubtaskKey == key && d.Kind == "publish" {
				cmd("publish", d.ID)
				cmd("worker", "--once")
				return
			}
		}
		t.Fatalf("no publish decision for %s: %+v", key, snap(t, repo).Inbox())
	}
	if inbox := snap(t, repo).Inbox(); len(inbox) != 2 {
		t.Fatalf("%+v", inbox)
	}
	gate("api")
	gate("docs")
	first := state()
	if len(first.Publications) != 2 || first.Subtasks[1].BaseCommit != "" {
		t.Fatal(first)
	}
	// Simulate GitHub's squash merge with a new commit ID. The next worker
	// must fetch from the remote, even when local main stays untouched.
	merge := func(key string) string {
		t.Helper()
		task := state()
		part := subByKey(t, task, key)
		r, ok := task.ManagedReview(part.ID)
		if !ok || r.GitHub == nil {
			t.Fatalf("no hosted review for %s: %+v", key, task)
		}
		tip := git(t, remote, "rev-parse", "main")
		tree := git(t, remote, "merge-tree", "--write-tree", tip, r.GitHub.HeadCommit)
		sha := git(t, remote, "commit-tree", tree, "-p", tip, "-m", "Merge "+key)
		git(t, remote, "update-ref", "refs/heads/main", sha, tip)
		hostMarker(t, remote, fmt.Sprintf("%d.merged", r.GitHub.Number), sha)
		cmd("pr", "sync", id)
		cmd("worker", "--once")
		return sha
	}
	merge("docs")
	if subByKey(t, state(), "web").BaseCommit != "" {
		t.Fatal("released unrelated dependency")
	}
	api := merge("api")
	if got := subByKey(t, state(), "web"); got.BaseCommit != api || got.Status != "review" {
		t.Fatal(got)
	}
	gate("web")
	if got := state(); got.Status != "published" || len(got.Reviews) != 3 {
		t.Fatal(got)
	}
	tip := merge("web")
	got := state()
	if got.Status != "complete" || got.LandingCommit != "" || git(t, repo, "rev-parse", "main") != got.BaseCommit {
		t.Fatal(got)
	}
	last := map[string]string{}
	for _, c := range got.Checks() {
		if c.Status != "passed" {
			t.Fatal(c)
		}
		last[c.Subtask+c.Phase] = c.Commit
	}
	for _, key := range []string{"apigithub_check", "docsgithub_check", "webgithub_check", "parent_check", "submitted_check"} {
		if last[key] != tip {
			t.Fatalf("expected %s at %s: %+v", key, tip, last)
		}
	}
}

func TestFeedbackUpdatesOnlyTheSelectedPullRequest(t *testing.T) {
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Route = []string{"sh", "-c", `echo '{"deliverables":[{"key":"a","prompt":"A"},{"key":"b","prompt":"B"}]}'`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in A*) echo first > feature;; B*) echo help > docs;; esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `
test "$VIBEQ_REVIEW_URL" = https://github.com/fixture/project/pull/1
case "$VIBEQ_PROMPT" in *"Keep the previous default"*) exit 1 ;; esac
case "$VIBEQ_PROMPT" in *"Use violet"*) ;; *) exit 1 ;; esac
echo violet > feature
echo VIBEQ_SUMMARY=Violet`}
	cfg.Commands.Review = []string{"sh", "-ec", `
if grep -q violet feature 2>/dev/null; then
  case "$VIBEQ_PROMPT" in *"Use violet"*) ;; *) exit 1 ;; esac
fi`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := cmd("submit", "--deliver", "github", "More colors")
	cmd("worker", "--once")
	state := func() store.Task { return snap(t, repo).Tasks[0] }
	decision := func(key string) store.Decision {
		t.Helper()
		for _, d := range snap(t, repo).Inbox() {
			if d.SubtaskKey == key {
				return d
			}
		}
		t.Fatalf("missing action for %s: %+v", key, state().Publications)
		return store.Decision{}
	}
	first := decision("a")
	cmd("publish", first.ID)
	cmd("worker", "--once")
	cmd("publish", decision("b").ID)
	cmd("worker", "--once")
	hostMarker(t, remote, "1.changes", "1")
	cmd("pr", "sync", id)
	feedback := decision("a")
	if feedback.Action != "revise" || !strings.HasSuffix(feedback.ReviewURL, "/1") {
		t.Fatal(feedback)
	}
	before := state()
	a := subByKey(t, before, "a")
	b := subByKey(t, before, "b")
	cmd("pr", "revise", id, feedback.ReviewURL, "Use violet")
	if cli.Run([]string{"--repo", repo, "pr", "revise", id, feedback.ReviewURL, "Make red"}) == 0 {
		t.Fatal("concurrent revision accepted")
	}
	cmd("worker", "--once")
	newDecision := decision("a")
	if first.ID == newDecision.ID || newDecision.Action != "publish" || first.Candidate == newDecision.Candidate {
		t.Fatal(first, newDecision)
	}
	got := state()
	if subByKey(t, got, "b").CandidateCommit != b.CandidateCommit {
		t.Fatal("other PR modified")
	}
	if git(t, remote, "rev-parse", "vibeq/"+a.ID) != first.Candidate {
		t.Fatal("pushed without approval")
	}
	if git(t, repo, "show", newDecision.Candidate+":feature") != "violet" {
		t.Fatal("wrong revision")
	}
	var checks int
	for _, c := range got.Checks() {
		if c.Subtask == "a" && c.Commit == newDecision.Candidate && c.Status == "passed" {
			checks++
		}
	}
	if checks != 2 {
		t.Fatal(got.Checks())
	}
	if err := os.Remove(filepath.Join(remote, "fixture", "1.changes")); err != nil {
		t.Fatal(err)
	}
	cmd("publish", newDecision.ID)
	cmd("worker", "--once")
	got = state()
	if len(got.Reviews) != 2 || git(t, remote, "rev-parse", "vibeq/"+a.ID) != newDecision.Candidate || git(t, remote, "rev-parse", "vibeq/"+b.ID) != b.CandidateCommit {
		t.Fatal(got.Publications)
	}
	if got := snap(t, repo).Inbox(); len(got) != 0 {
		t.Fatal(got)
	}
}

// Open a managed PR on the isolated host for tests that exercise later
// decisions. The check writes a marker outside the checkout so a refresh
// that accidentally executes project code is observable.
func openHostedPR(t *testing.T, delivery string) (repo, remote, id, url, marker string) {
	t.Helper()
	repo = initRepo(t)
	remote = testutil.GitHub(t, repo)
	marker = filepath.Join(t.TempDir(), "checked")
	t.Setenv("VIBEQ_TEST_CHECK", marker)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", "echo primary > palette"}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `echo "$VIBEQ_COMMIT" >> "$VIBEQ_TEST_CHECK"
if test -f "$VIBEQ_TEST_ORIGIN/fixture/changes-during-check"; then touch "$VIBEQ_TEST_ORIGIN/fixture/1.changes"; fi
test ! -f "$VIBEQ_TEST_ORIGIN/fixture/fail-check"
grep -q primary palette`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id = cmd("submit", "--deliver", delivery, "--branch", "main", "Choose the main color")
	cmd("worker", "--once")
	d := snap(t, repo).Inbox()[0]
	cmd("publish", d.ID)
	cmd("worker", "--once")
	s := snap(t, repo)
	if len(s.Tasks) != 1 || len(s.Tasks[0].Reviews) != 1 || s.Tasks[0].Reviews[0].GitHub == nil {
		t.Fatal(s)
	}
	url = s.Tasks[0].Reviews[0].URL
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	return
}

func TestOutsideEditsStayUntrustedUntilChecked(t *testing.T) {
	repo, remote, id, url, marker := openHostedPR(t, "review")
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal("accepted", args)
		}
	}
	current := func() store.Task { return snap(t, repo).Tasks[0] }
	old := current().CandidateCommit
	if current().Status != "published" {
		t.Fatal(current())
	}
	work := filepath.Join(t.TempDir(), "reviewer")
	git(t, repo, "clone", "--branch", "vibeq/"+id, remote, work)
	outsideEdit := func(text string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, "palette"), []byte(text+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		git(t, work, "commit", "-am", "reviewer edit")
		git(t, work, "push", "origin", "HEAD:refs/heads/vibeq/"+id)
		head := git(t, work, "rev-parse", "HEAD")
		git(t, remote, "update-ref", "refs/pull/1/head", head)
		return head
	}
	assertNoChecks := func() {
		t.Helper()
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("ran project checks without the matching consent", err)
		}
	}
	first := outsideEdit("bad")
	cmd("pr", "sync", id, url)
	cmd("worker", "--once")
	if task := current(); task.Status != "review" || task.Publications[0].State != "changed" || task.CandidateCommit != old {
		t.Fatal(task)
	}
	if d := snap(t, repo).Inbox()[0]; d.Action != "recheck" || d.Candidate != first {
		t.Fatal(d)
	}
	patch := cmd("pr", "diff", id, url)
	if !strings.Contains(patch, "-primary") || !strings.Contains(patch, "+bad") || !strings.Contains(patch, first) {
		t.Fatal(patch)
	}
	reject("pr", "recheck", id, url, old)
	reject("pr", "revise", id, url, "ignore the changes")
	cmd("pr", "recheck", id, url, first)
	reject("pr", "recheck", id, url, first)
	second := outsideEdit("bad again")
	cmd("worker", "--once")
	assertNoChecks()
	cmd("pr", "sync", id, url)
	reject("pr", "recheck", id, url, first)
	cmd("pr", "recheck", id, url, second)
	cmd("worker", "--once")
	cmd("pr", "sync", id, url)
	if p := current().Publications[0]; p.State != "changed" || p.PublishedCommit != old || !strings.Contains(p.Failure, "failed") {
		t.Fatal(p)
	}
	if b, err := os.ReadFile(marker); err != nil || strings.TrimSpace(string(b)) != second {
		t.Fatal(string(b), err)
	}
	third := outsideEdit("primary and backup")
	cmd("pr", "sync", id, url)
	cmd("pr", "recheck", id, url, third)
	cmd("worker", "--once")
	task := current()
	if task.Status != "published" || task.CandidateCommit != third || task.Publications[0].PublishedCommit != third || passedCommit(t, task, "pr_review") != third || passedCommit(t, task, "pr_check") != third {
		t.Fatal(task)
	}
	if summary := task.CheckSummary(); summary != "Checks · 1 placeholder · 1 passed" {
		t.Fatal(summary, task.Checks())
	}
	if git(t, remote, "rev-parse", "vibeq/"+id) != third || git(t, repo, "rev-parse", "main") != task.BaseCommit || len(snap(t, repo).Inbox()) != 0 {
		t.Fatal("unexpected local or remote write")
	}
}

func TestDirectedHostedMergeChecksEveryBoundary(t *testing.T) {
	repo, remote, id, url, marker := openHostedPR(t, "github")
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	task := func() store.Task { return snap(t, repo).Tasks[0] }
	original := task()
	head, base := original.CandidateCommit, original.BaseCommit
	args := func(base, head, method string) []string { return []string{"pr", "merge", id, url, base, head, method} }
	reject := func(base, head, method string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args(base, head, method)...)) == 0 {
			t.Fatal("accepted", base, head, method)
		}
	}
	checkFailed := func(part string) {
		t.Helper()
		p := task().Publications[0]
		if p.State != "merge_failed" || !strings.Contains(p.Failure, part) {
			t.Fatalf("expected %s in %+v", part, p)
		}
	}
	clear := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(remote, "fixture", name)); err != nil {
			t.Fatal(err)
		}
	}
	didNotSend := func() {
		t.Helper()
		if _, err := os.Stat(filepath.Join(remote, "fixture", "1.merge_request")); !os.IsNotExist(err) {
			t.Fatal("unexpected merge attempt")
		}
	}
	reject(base, head, "merge") // required review pending
	hostMarker(t, remote, "1.approved", "")
	cmd("pr", "sync", id, url)
	reject(base, head, "auto")
	reject(head, base, "squash")
	cmd(args(base, head, "squash")...)
	reject(base, head, "squash") // repeat decision
	// The target changes before the queued worker can run.
	tree := git(t, remote, "rev-parse", "main^{tree}")
	newBase := git(t, remote, "commit-tree", tree, "-p", base, "-m", "coworker")
	git(t, remote, "update-ref", "refs/heads/main", newBase, base)
	cmd("worker", "--once")
	checkFailed("target moved")
	didNotSend()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ran checks after the merge target moved")
	}
	reject(base, head, "merge")
	// A failing local check must prevent the remote write.
	hostMarker(t, remote, "fail-check", "")
	cmd(args(newBase, head, "squash")...)
	cmd("worker", "--once")
	checkFailed("check failed")
	didNotSend()
	clear("fail-check")
	// The check can take minutes. Approval might be revoked in that window.
	hostMarker(t, remote, "changes-during-check", "")
	cmd(args(newBase, head, "squash")...)
	cmd("worker", "--once")
	checkFailed("asked for changes")
	didNotSend()
	reject(newBase, head, "squash")
	clear("1.changes")
	clear("changes-during-check")
	cmd("pr", "sync", id, url)
	// Model a race between the last read and PUT. GitHub rejects the
	// expected head. The worker cannot turn this into an automatic retry.
	hostMarker(t, remote, "1.moved", "")
	cmd(args(newBase, head, "squash")...)
	cmd("worker", "--once")
	cmd("worker", "--once")
	checkFailed("pull request changed")
	if git(t, remote, "rev-parse", "main") != newBase {
		t.Fatal("moved target after rejection")
	}
	clear("1.moved")
	hostMarker(t, remote, "drop-merge-response", "")
	cmd(args(newBase, head, "squash")...)
	cmd("worker", "--once")
	got := task()
	if got.Status != "complete" || got.LandingCommit != "" || got.Publications[0].State != "merged" || got.Publications[0].MergeMethod != "squash" {
		t.Fatalf("did not recover the merged PR: %+v", got.Publications)
	}
	merged := git(t, remote, "rev-parse", "main")
	if merged == head || merged != got.Publications[0].MergeCommit || passedCommit(t, got, "github_check") != merged ||
		git(t, remote, "show", "main:palette") != "primary" || git(t, repo, "rev-parse", "main") != base {
		t.Fatal("wrong final result")
	}
	if b, err := os.ReadFile(filepath.Join(remote, "fixture", "1.attempts")); err != nil || string(b) != "requested\nrequested\n" {
		t.Fatal(string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(remote, "fixture", "1.merge_request")); err != nil || !strings.Contains(string(b), head) || !strings.Contains(string(b), "squash") {
		t.Fatal(string(b), err)
	}
	reject(newBase, head, "merge")
}

func TestThreePullRequestsPreserveConflictingEdits(t *testing.T) {
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	cfg := config.Default()
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Route = []string{"sh", "-c", `echo '{"deliverables":[
 {"key":"save","prompt":"Save weekly delivery","check":"grep -q weekly README.md"},
 {"key":"help","prompt":"Describe daily delivery","check":"grep -q daily README.md"},
 {"key":"view","prompt":"Show the preference","depends_on":["save"],"check":"test -f display"}
 ],"parent_check":"grep -q daily README.md && grep -q weekly README.md && test -f display"}'`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in
 Save*) echo weekly > README.md ;;
 Describe*) echo daily > README.md ;;
 Show*) grep -q weekly README.md; echo weekly > display ;;
 *) exit 1 ;;
esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `test "$VIBEQ_REVIEW_URL" = https://github.com/fixture/project/pull/2
grep -q '^<<<<<<<' README.md
case "$VIBEQ_PROMPT" in *"Save weekly delivery"*) ;; *) exit 1 ;; esac
case "$VIBEQ_PROMPT" in
 *"Incomplete fix"*) echo 'daily only' > README.md ;;
 *"Keep both options"*) echo 'daily and weekly' > README.md ;;
 *) exit 2 ;;
esac`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := cmd("submit", "--deliver", "github", "--branch", "main", "Support daily and weekly delivery")
	task := func() store.Task { return snap(t, repo).Tasks[0] }
	work := func() { cmd("worker", "--once") }
	get := func(key string) store.Publication {
		t.Helper()
		s := task()
		p, ok := s.Publication(subByKey(t, s, key).ID)
		if !ok {
			t.Fatalf("no PR for %s, %+v", key, s.Publications)
		}
		return p
	}
	publish := func(key string) {
		t.Helper()
		for _, d := range snap(t, repo).Inbox() {
			if d.SubtaskKey == key && d.Action == "publish" {
				cmd("publish", d.ID)
				work()
				return
			}
		}
		t.Fatalf("missing approval for %s: %+v", key, snap(t, repo).Inbox())
	}
	merge := func(key string) {
		t.Helper()
		p := get(key)
		r, _ := task().ManagedReview(p.WorkID)
		hostMarker(t, remote, fmt.Sprintf("%d.approved", r.GitHub.Number), "")
		cmd("pr", "sync", id, r.URL)
		r, _ = task().ManagedReview(p.WorkID)
		cmd("pr", "merge", id, r.URL, r.GitHub.BaseCommit, r.GitHub.HeadCommit, "merge")
		work()
		if got := get(key); got.State != "merged" {
			t.Fatalf("%s: %+v", key, got)
		}
	}
	work()
	publish("save")
	publish("help")
	help := get("help")
	if part := subByKey(t, task(), "view"); part.BaseCommit != "" {
		t.Fatal("dependent ran early", part)
	}
	merge("save")
	if part := subByKey(t, task(), "view"); part.BaseCommit != get("save").MergeCommit {
		t.Fatal(part)
	}
	hostMarker(t, remote, "2.conflict", "")
	cmd("pr", "sync", id, help.URL)
	publish("view")
	view := get("view")
	cmd("pr", "revise", id, help.URL, "Incomplete fix")
	work()
	if failed := get("help"); failed.State != "revision_failed" || failed.PublishedCommit != help.PublishedCommit {
		t.Fatal(failed)
	}
	if got := git(t, remote, "show", help.Branch()+":README.md"); got != "daily" {
		t.Fatal("unapproved broken fix published", got)
	}
	cmd("pr", "revise", id, help.URL, "Keep both options")
	work()
	if revised := get("help"); revised.State != "ready" || revised.URL != help.URL || revised.Candidate == help.PublishedCommit {
		t.Fatal(revised)
	}
	if git(t, remote, "rev-parse", view.Branch()) != view.PublishedCommit {
		t.Fatal("changed an unrelated pull request")
	}
	if err := os.Remove(filepath.Join(remote, "fixture", "2.conflict")); err != nil {
		t.Fatal(err)
	}
	publish("help")
	merge("help")
	merge("view")
	got := task()
	if got.Status != "complete" || len(got.Reviews) != 3 || len(got.Publications) != 3 || got.BaseCommit != git(t, repo, "rev-parse", "main") || git(t, remote, "show", "main:README.md") != "daily and weekly" || git(t, remote, "show", "main:display") != "weekly" {
		t.Fatalf("unexpected end state %s %+v", got.Status, got.Publications)
	}
}

func TestSlowHostedReadLeavesOtherDeliveryAndLocalWorkerAvailable(t *testing.T) {
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	cfg := config.Default()
	cfg.ParallelTasks = 1
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	cfg.Commands.Work = []string{"sh", "-ec", `echo "$VIBEQ_TASK_PROMPT" > progress`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", "test -s progress"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{"first", "second"} {
		run(t, repo, "submit", "--deliver", "github", "--branch", "main", prompt)
	}
	run(t, repo, "worker", "--once")
	decisions := snap(t, repo).Inbox()
	if len(decisions) != 2 {
		t.Fatal(decisions)
	}
	hostMarker(t, remote, "1.slow", "")
	run(t, repo, "publish", decisions[0].ID)
	_, wait := startQueue(t, repo)
	folder := filepath.Join(remote, "fixture")
	awaitCondition(t, "first GitHub read in progress", func() bool { return hasGate(folder, "1.reading") })
	run(t, repo, "publish", decisions[1].ID)
	run(t, repo, "submit", "--branch", "main", "local")
	awaitCondition(t, "unrelated PR published", func() bool { return hasGate(folder, "2.ref") })
	awaitCondition(t, "local landing", func() bool {
		for _, task := range snap(t, repo).Tasks {
			if task.Prompt == "local" && task.Status == "complete" {
				return true
			}
		}
		return false
	})
	if err := os.Remove(filepath.Join(folder, "1.slow")); err != nil {
		t.Fatal(err)
	}
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	all := snap(t, repo)
	for _, task := range all.Tasks {
		if task.Hosted() && (len(task.Reviews) != 1 || task.Reviews[0].GitHub == nil) {
			t.Fatal(task.Publications)
		}
	}
	if git(t, repo, "show", "main:progress") != "local" {
		t.Fatal("hosted task landed locally")
	}
	hostMarker(t, remote, "offline", "")
	if cli.Run([]string{"--repo", repo, "pr", "sync"}) == 0 {
		t.Fatal("reported success while offline")
	}
	offline := snap(t, repo)
	if len(offline.Inbox()) != 2 {
		t.Fatal(offline.Inbox())
	}
	for _, task := range offline.Tasks {
		if task.Hosted() && (task.Reviews[0].GitHub == nil || task.Reviews[0].SyncError == "" || task.Status == "complete") {
			t.Fatal(task.Reviews)
		}
	}
	if err := os.Remove(filepath.Join(folder, "offline")); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "pr", "sync")
	if len(snap(t, repo).Inbox()) != 0 {
		t.Fatal("stale offline warnings")
	}
}
