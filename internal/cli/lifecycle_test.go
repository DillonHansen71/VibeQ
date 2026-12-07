package cli_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

// TestLocalLifecycle is the increment-1 proof:
// two childless Vibing tasks from one base, a worker restart, a merge while
// the other stays pending, a checked-out target (clean and dirty), and a kill
// after the ref update but before SQLite records delivery.
func TestLocalLifecycle(t *testing.T) {
	exitIfChild()
	repo := initRepo(t)
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(paths.Log(repo))
			t.Logf("worker log:\n%s", b)
		}
	})
	writeConfig(t, repo)

	run(t, repo, "submit", "--branch", "main", "--check", "grep -q alpha alpha.txt", "add alpha marker")
	run(t, repo, "submit", "--branch", "main", "--check", "grep -q beta beta.txt", "add beta marker")
	runWorker(t, repo, false)

	first := snap(t, repo)
	alpha := taskNamed(t, first, "alpha")
	beta := taskNamed(t, first, "beta")
	if alpha.BaseCommit != beta.BaseCommit {
		t.Fatalf("tasks did not start from the same commit: %s %s", alpha.BaseCommit, beta.BaseCommit)
	}
	if alpha.Status != "merge_pending" || beta.Status != "merge_pending" {
		t.Fatalf("statuses alpha=%s beta=%s", alpha.Status, beta.Status)
	}
	if parent(t, repo, passedCommit(t, alpha, "work")) != alpha.BaseCommit {
		t.Fatal("alpha candidate was not built on the base commit")
	}
	if parent(t, repo, passedCommit(t, beta, "work")) != beta.BaseCommit {
		t.Fatal("beta candidate was not built on the base commit")
	}
	if passedCommit(t, alpha, "model_review") != passedCommit(t, alpha, "work") {
		t.Fatal("model review was not bound to the candidate commit")
	}

	// Close and reopen: the worker process has exited, and a new invocation
	// still sees both tasks waiting to merge.
	reopened := statusJSON(t, repo)
	if !strings.Contains(reopened, alpha.ID) || !strings.Contains(reopened, "merge_pending") {
		t.Fatalf("reopened status:\n%s", reopened)
	}

	run(t, repo, "merge", alpha.ID)
	runWorker(t, repo, false)
	afterFirst := snap(t, repo)
	alpha = taskNamed(t, afterFirst, "alpha")
	beta = taskNamed(t, afterFirst, "beta")
	if alpha.Status != "complete" || beta.Status != "merge_pending" {
		t.Fatalf("after first merge alpha=%s beta=%s", alpha.Status, beta.Status)
	}
	tip := git(t, repo, "rev-parse", "refs/heads/main")
	if tip != alpha.LandingCommit {
		t.Fatalf("branch tip %s, alpha landing %s", tip, alpha.LandingCommit)
	}

	git(t, repo, "switch", "main")
	if git(t, repo, "status", "--porcelain=v1") != "" {
		t.Fatal("expected a clean checkout")
	}
	run(t, repo, "merge", beta.ID)
	runWorker(t, repo, false)
	blocked := snap(t, repo)
	beta = taskNamed(t, blocked, "beta")
	if beta.Status != "merge_pending" || !beta.NeedsInput {
		t.Fatalf("clean checkout should block merge: %+v", beta.Parent)
	}
	if git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("blocked merge moved the branch")
	}
	in := openInput(t, blocked, beta.ID)
	if !strings.Contains(in.Summary, "checked out") || !strings.Contains(in.Evidence, "clean checkout") {
		t.Fatalf("input = %+v", in)
	}

	dirtyPath := filepath.Join(repo, "dirty.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	porcelain := git(t, repo, "status", "--porcelain=v1")
	run(t, repo, "retry", beta.ID)
	runWorker(t, repo, false)
	body, err := os.ReadFile(dirtyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "keep me\n" || git(t, repo, "status", "--porcelain=v1") != porcelain {
		t.Fatalf("dirty checkout changed: porcelain %q file %q", git(t, repo, "status", "--porcelain=v1"), body)
	}
	still := taskNamed(t, snap(t, repo), "beta")
	if still.Status != "merge_pending" || git(t, repo, "rev-parse", "refs/heads/main") != tip {
		t.Fatal("dirty checkout did not stay pending")
	}
	prove(t, "checkout left untouched")

	git(t, repo, "switch", "--detach")
	if git(t, repo, "branch", "--show-current") != "" {
		t.Fatal("branch still checked out after detach")
	}
	if err := os.WriteFile(paths.Fault(repo), []byte(engine.FaultAfterRefUpdate+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "retry", beta.ID)
	runWorker(t, repo, true)
	os.Remove(paths.Fault(repo))

	landed := git(t, repo, "rev-parse", "refs/heads/main")
	if landed == tip {
		t.Fatal("ref update did not move the branch")
	}
	if parent(t, repo, landed) != alpha.LandingCommit {
		t.Fatalf("landing parent %s, want alpha %s", parent(t, repo, landed), alpha.LandingCommit)
	}
	mid := snap(t, repo)
	beta = taskNamed(t, mid, "beta")
	if beta.Status == "complete" {
		t.Fatal("delivery was recorded before restart")
	}
	open := 0
	for _, att := range mid.Merges {
		if att.ParentID == beta.ID && att.Status == "open" {
			open++
			if att.LandingCommit != landed {
				t.Fatalf("open attempt landing %s, tip %s", att.LandingCommit, landed)
			}
		}
	}
	if open != 1 {
		t.Fatalf("open attempts = %d\n%+v", open, mid.Merges)
	}
	if passedCommit(t, beta, "merge_acceptance") != landed {
		t.Fatalf("merge evidence %s, tip %s", passedCommit(t, beta, "merge_acceptance"), landed)
	}
	if passedCommit(t, beta, "acceptance") == landed {
		t.Fatal("candidate acceptance was recorded against the rebuilt landing commit")
	}

	runWorker(t, repo, false)
	if git(t, repo, "rev-parse", "refs/heads/main") != landed {
		t.Fatal("restart changed the branch tip")
	}
	done := snap(t, repo)
	beta = taskNamed(t, done, "beta")
	if beta.Status != "complete" || beta.LandingCommit != landed {
		t.Fatalf("beta after restart: %+v", beta.Parent)
	}
	if countStatus(done, beta.ID, "delivered") != 1 || countStatus(done, beta.ID, "open") != 0 {
		t.Fatalf("delivery count: %+v", done.Merges)
	}
	runWorker(t, repo, false)
	if git(t, repo, "rev-parse", "refs/heads/main") != landed {
		t.Fatal("second restart changed the branch tip")
	}
	if countStatus(snap(t, repo), beta.ID, "delivered") != 1 {
		t.Fatal("delivery was recorded twice")
	}
	prove(t, "delivery recorded once")
	tree := git(t, repo, "ls-tree", "-r", "--name-only", "refs/heads/main")
	if tree != "README.md\nalpha.txt\nbeta.txt" {
		t.Fatalf("tree = %q", tree)
	}
	body, err = os.ReadFile(dirtyPath)
	if err != nil || string(body) != "keep me\n" {
		t.Fatalf("local edit did not survive: %v %q", err, body)
	}
}

func exitIfChild() {
	if os.Getenv("VIBEQ_CHILD") != "" {
		os.Exit(cli.Run([]string{"--repo", os.Getenv("VIBEQ_REPO"), "worker", "--once"}))
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "README.md")
	git(t, dir, "commit", "-m", "init")
	git(t, dir, "switch", "--detach")
	return dir
}

func writeConfig(t *testing.T, repo string) {
	t.Helper()
	cfg := config.Default()
	cfg.RetryLimit = 0
	cfg.Commands.Work = []string{"sh", "-c", `
case "$VIBEQ_PROMPT" in
  *alpha*) printf 'alpha\n' > alpha.txt ;;
  *beta*) printf 'beta\n' > beta.txt ;;
  *) echo "unexpected: $VIBEQ_PROMPT" >&2; exit 1 ;;
esac
`}
	cfg.Commands.Review = []string{"sh", "-c", `test -n "$VIBEQ_COMMIT" && test "$VIBEQ_COMMIT" = "$(git rev-parse HEAD)"`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, repo string, args ...string) {
	t.Helper()
	code := cli.Run(append([]string{"--repo", repo}, args...))
	if code != 0 {
		t.Fatalf("vibeq %s exited %d", strings.Join(args, " "), code)
	}
}

func runWorker(t *testing.T, repo string, fault bool) {
	t.Helper()
	kind := "worker"
	if fault {
		kind = "fault"
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout=90s")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "VIBEQ_CHILD="+kind, "VIBEQ_REPO="+repo)
	out, err := cmd.CombinedOutput()
	if fault {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 75 {
			return
		}
		t.Fatalf("fault worker: %v\n%s", err, out)
	}
	if err != nil {
		t.Fatalf("worker: %v\n%s", err, out)
	}
}

func snap(t *testing.T, repo string) store.Snapshot {
	t.Helper()
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s, err := st.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func statusJSON(t *testing.T, repo string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	code := cli.Run([]string{"--repo", repo, "status", "--json"})
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	r.Close()
	if code != 0 {
		t.Fatalf("status exited %d\n%s", code, buf.String())
	}
	return buf.String()
}

func taskNamed(t *testing.T, s store.Snapshot, part string) store.Task {
	t.Helper()
	for _, task := range s.Tasks {
		if strings.Contains(task.Prompt, part) {
			return task
		}
	}
	t.Fatalf("no task containing %q", part)
	return store.Task{}
}

func passedCommit(t *testing.T, task store.Task, phase string) string {
	t.Helper()
	var commit string
	for _, p := range task.Phases {
		if p.Phase == phase && p.Status == "passed" && p.CommitID != "" {
			commit = p.CommitID
		}
	}
	if commit == "" {
		t.Fatalf("no passed %s phase on %s", phase, task.ID)
	}
	return commit
}

func openInput(t *testing.T, s store.Snapshot, id string) store.InputRequest {
	t.Helper()
	for _, in := range s.Inputs {
		if in.ParentID == id {
			return in
		}
	}
	t.Fatalf("no open input for %s", id)
	return store.InputRequest{}
}

func countStatus(s store.Snapshot, id, status string) int {
	n := 0
	for _, att := range s.Merges {
		if att.ParentID == id && att.Status == status {
			n++
		}
	}
	return n
}

func parent(t *testing.T, repo, commit string) string {
	t.Helper()
	return git(t, repo, "rev-parse", commit+"^1")
}

func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
