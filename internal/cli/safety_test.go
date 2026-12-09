package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
)

func TestMain(m *testing.M) {
	if os.Getenv("VIBEQ_CHILD") != "" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "vibeq-proof-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "lines")
	os.Setenv("VIBEQ_PROOF", path)
	code := m.Run()
	if b, err := os.ReadFile(path); err == nil {
		os.Stdout.Write(b)
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func prove(t *testing.T, phrase string) {
	t.Helper()
	path := os.Getenv("VIBEQ_PROOF")
	if path == "" {
		t.Fatal("VIBEQ_PROOF is unset")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, phrase); err != nil {
		t.Fatal(err)
	}
	t.Log(phrase)
}

func logOnFail(t *testing.T, repo string) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(paths.Log(repo))
			t.Logf("worker log:\n%s", b)
		}
	})
}

func armFault(t *testing.T, repo, token string) {
	t.Helper()
	if err := os.WriteFile(paths.Fault(repo), []byte(token+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestKillBeforeRefUpdate kills the worker after the merge-attempt row is stored
// and before the branch ref moves. Restart finalizes that same landing once.
func TestKillBeforeRefUpdate(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeConfig(t, repo)

	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	if task.Status != "merge_pending" {
		t.Fatalf("status %s", task.Status)
	}
	tip := git(t, repo, "rev-parse", "refs/heads/main")

	armFault(t, repo, engine.FaultBeforeRefUpdate)
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, true)
	os.Remove(paths.Fault(repo))

	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("pre-ref fault moved the branch")
	}
	mid := snap(t, repo)
	task = taskNamed(t, mid, "alpha")
	if task.Status == "complete" {
		t.Fatal("delivery was recorded before the ref update")
	}
	var landing string
	open := 0
	for _, att := range mid.Merges {
		if att.ParentID == task.ID && att.Status == "open" {
			open++
			landing = att.LandingCommit
			if att.ExpectedCommit != tip {
				t.Fatalf("expected %s, tip %s", att.ExpectedCommit, tip)
			}
		}
	}
	if open != 1 || landing == "" || landing == tip {
		t.Fatalf("open attempts = %d landing %s", open, landing)
	}
	if parent(t, repo, landing) != tip {
		t.Fatalf("stored landing parent %s, tip %s", parent(t, repo, landing), tip)
	}

	runWorker(t, repo, false)
	if git(t, repo, "rev-parse", "refs/heads/main") != landing {
		t.Fatal("restart did not land the stored commit")
	}
	done := snap(t, repo)
	task = taskNamed(t, done, "alpha")
	if task.Status != "complete" || task.LandingCommit != landing {
		t.Fatalf("after restart: %+v", task.Parent)
	}
	if countStatus(done, task.ID, "delivered") != 1 || countStatus(done, task.ID, "open") != 0 {
		t.Fatalf("attempts: %+v", done.Merges)
	}
	runWorker(t, repo, false)
	if git(t, repo, "rev-parse", "refs/heads/main") != landing {
		t.Fatal("second restart moved the tip")
	}
	if countStatus(snap(t, repo), task.ID, "delivered") != 1 {
		t.Fatal("delivery was recorded twice")
	}
	prove(t, "delivery recorded once")
}

// TestAmbiguousTip moves the branch while a landing is prepared. The task needs
// input and the branch stays on the external commit.
func TestAmbiguousTip(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeConfig(t, repo)

	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	tip := git(t, repo, "rev-parse", "refs/heads/main")

	armFault(t, repo, engine.FaultBeforeRefUpdate)
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, true)
	os.Remove(paths.Fault(repo))
	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("pre-ref fault moved the branch")
	}

	tree := git(t, repo, "rev-parse", tip+"^{tree}")
	sibling := git(t, repo, "commit-tree", tree, "-p", tip, "-m", "external tip move")
	git(t, repo, "update-ref", "refs/heads/main", sibling, tip)

	runWorker(t, repo, false)
	if git(t, repo, "rev-parse", "refs/heads/main") != sibling {
		t.Fatal("ambiguous tip moved the branch")
	}
	got := snap(t, repo)
	task = taskNamed(t, got, "alpha")
	if task.Status == "complete" || !task.NeedsInput {
		t.Fatalf("ambiguous tip status: %+v", task.Parent)
	}
	in := openInput(t, got, task.ID)
	if !strings.Contains(in.Summary, "ambiguous") || !strings.Contains(in.Summary, "delivery is ambiguous") {
		t.Fatalf("summary = %q", in.Summary)
	}
	if countStatus(got, task.ID, "delivered") != 0 {
		t.Fatalf("delivered an ambiguous landing: %+v", got.Merges)
	}
	prove(t, "ambiguous tip")
}

// TestCompareAndSwapRebuild loses the compare-and-swap because the tip moves
// in that window, then rebuilds onto the new tip and lands once.
func TestCompareAndSwapRebuild(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeConfig(t, repo)

	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	tip := git(t, repo, "rev-parse", "refs/heads/main")

	armFault(t, repo, engine.FaultMoveTipBeforeCAS)
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)
	if _, err := os.Stat(paths.Fault(repo)); !os.IsNotExist(err) {
		t.Fatal("tip-move fault was not consumed")
	}

	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if landed == tip {
		t.Fatal("rebuild did not move the branch")
	}
	nudge := parent(t, repo, landed)
	if parent(t, repo, nudge) != tip {
		t.Fatalf("nudge parent %s, original tip %s", parent(t, repo, nudge), tip)
	}
	if git(t, repo, "log", "-1", "--format=%s", nudge) != "external tip move" {
		t.Fatalf("nudge message = %q", git(t, repo, "log", "-1", "--format=%s", nudge))
	}
	done := snap(t, repo)
	task = taskNamed(t, done, "alpha")
	if task.Status != "complete" || task.LandingCommit != landed {
		t.Fatalf("after rebuild: %+v", task.Parent)
	}
	if countStatus(done, task.ID, "delivered") != 1 {
		t.Fatalf("attempts: %+v", done.Merges)
	}
	if !strings.Contains(git(t, repo, "ls-tree", "-r", "--name-only", "refs/heads/main"), "alpha.txt") {
		t.Fatal("rebuilt landing is missing the task file")
	}
	prove(t, "rebuild after a moved tip")
}

// A dirty linked checkout waits, then fast-forwards in place once clean.
func TestSecondWorktreeCheckout(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	writeConfig(t, repo)

	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "alpha")
	tip := git(t, repo, "rev-parse", "refs/heads/main")

	other := filepath.Join(t.TempDir(), "checkout")
	git(t, repo, "worktree", "add", other, "main")
	dirtyPath := filepath.Join(other, "local.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)
	body, err := os.ReadFile(dirtyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "keep me\n" {
		t.Fatalf("second worktree file changed: %q", body)
	}
	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("dirty second worktree moved the branch")
	}
	still := taskNamed(t, snap(t, repo), "alpha")
	if still.Status != "merge_pending" || !still.NeedsInput {
		t.Fatalf("dirty second worktree did not stay pending: %+v", still.Parent)
	}
	prove(t, "checkout left untouched")

	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}
	runWorker(t, repo, false)
	done := taskNamed(t, snap(t, repo), "alpha")
	if done.Status != "complete" || git(t, other, "branch", "--show-current") != "main" || git(t, other, "status", "--porcelain") != "" || git(t, other, "rev-parse", "HEAD") != done.LandingCommit {
		t.Fatalf("linked checkout did not fast-forward: %+v", done.Parent)
	}
	if git(t, repo, "branch", "--show-current") != "" {
		t.Fatal("unrelated checkout changed branches")
	}

}

// TestFailingAcceptance keeps the branch at its base when the check command fails.
func TestFailingAcceptance(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.Commands.Work = []string{"sh", "-c", "printf 'alpha\\n' > alpha.txt"}
	cfg.Commands.Review = []string{"true"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	base := git(t, repo, "rev-parse", "refs/heads/main")
	run(t, repo, "submit", "--branch", "main", "--check", "grep -q missing alpha.txt", "add alpha marker")
	runWorker(t, repo, false)

	got := snap(t, repo)
	task := taskNamed(t, got, "alpha")
	if task.CandidateCommit == "" || !task.NeedsInput || task.Status == "complete" || task.LandingCommit != "" {
		t.Fatalf("acceptance failure: %+v", task.Parent)
	}
	if git(t, repo, "rev-parse", "refs/heads/main") != base {
		t.Fatal("failed acceptance moved the branch")
	}
	tree := git(t, repo, "ls-tree", "-r", "--name-only", "refs/heads/main")
	if strings.Contains(tree, "alpha.txt") {
		t.Fatalf("failed acceptance landed the file: %q", tree)
	}
	in := openInput(t, got, task.ID)
	if !strings.HasPrefix(in.Summary, "acceptance check failed") || !strings.Contains(in.Evidence, task.CandidateCommit) {
		t.Fatalf("input = %+v", in)
	}
	prove(t, "failed acceptance does not land")
}

// TestConfigSnapshotHeld runs the work command captured at submit, not a later edit.
func TestConfigSnapshotHeld(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	logOnFail(t, repo)
	cfg := config.Default()
	cfg.AutoMerge = false // Exercise the explicit merge workflow.
	cfg.RetryLimit = 0
	cfg.Commands.Work = []string{"sh", "-c", "printf 'from-snapshot\\n' > marker.txt"}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"grep", "-q", "from-snapshot", "marker.txt"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "submit", "--branch", "main", "write the snapshot marker")

	cfg.Commands.Work = []string{"sh", "-c", "printf 'from-new\\n' > marker.txt"}
	cfg.Commands.Acceptance = []string{"false"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths.Config(repo))
	if err != nil || !strings.Contains(string(raw), "from-new") {
		t.Fatalf("live config was not replaced: %v %s", err, raw)
	}

	runWorker(t, repo, false)
	task := taskNamed(t, snap(t, repo), "snapshot")
	commit := passedCommit(t, task, "work")
	if git(t, repo, "show", commit+":marker.txt") != "from-snapshot" {
		t.Fatalf("work used the live command, blob = %q", git(t, repo, "show", commit+":marker.txt"))
	}
	if task.Status != "merge_pending" {
		t.Fatalf("status %s", task.Status)
	}

	run(t, repo, "merge", task.ID)
	runWorker(t, repo, false)
	done := taskNamed(t, snap(t, repo), "snapshot")
	if done.Status != "complete" {
		t.Fatalf("snapshot acceptance did not land: %+v", done.Parent)
	}
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	if git(t, repo, "show", tip+":marker.txt") != "from-snapshot" {
		t.Fatal("landed tree does not contain the snapshot output")
	}
}

func TestReusingPrivateWorktreePreservesAttachedBranch(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	base := git(t, repo, "rev-parse", "HEAD")
	dir := paths.Worktree(repo, "reuse")
	if err := gitx.EnsureDetached(repo, dir, base); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "switch", "-c", "harness-work")
	git(t, dir, "commit", "--allow-empty", "-m", "independent work")
	tip := git(t, dir, "rev-parse", "HEAD")
	if err := gitx.EnsureDetached(repo, dir, base); err != nil {
		t.Fatal(err)
	}
	if git(t, repo, "rev-parse", "harness-work") != tip || git(t, dir, "rev-parse", "--abbrev-ref", "HEAD") != "HEAD" || git(t, repo, "branch", "--show-current") != "main" {
		t.Fatal("reusing a worktree changed a named branch or the user's checkout")
	}
}
