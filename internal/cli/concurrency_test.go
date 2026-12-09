package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/engine"
)

// These gates let the test observe overlapping commands without relying on
// their normal duration. Work and acceptance still go through the real worker.
func gatedProject(t *testing.T) (repo, gates string) {
	t.Helper()
	repo, gates = initRepo(t), t.TempDir()
	t.Setenv("VIBEQ_TEST_GATES", gates)
	cfg := config.Default()
	cfg.RetryLimit = 0
	cfg.Commands.Plan = []string{"echo", "Add the requested file"}
	cfg.Commands.Work = []string{"sh", "-ec", `
name="$VIBEQ_TASK_PROMPT"
touch "$VIBEQ_TEST_GATES/work-$name"
while test ! -f "$VIBEQ_TEST_GATES/allow-$name"; do sleep 0.05; done
echo "$name" > "$name.txt"
`}
	cfg.Commands.Review = []string{"true"}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `
test -f "$VIBEQ_PROMPT.txt"
case "$PWD" in
  */merge-*)
    cd "$VIBEQ_TEST_GATES"
    mkdir landing || { touch overlap; exit 1; }
    touch "merge-$VIBEQ_PROMPT"
    while test ! -f allow-merges; do sleep 0.05; done
    rmdir landing
    ;;
esac
`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	return repo, gates
}

func signalGate(t *testing.T, gates, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(gates, name), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func hasGate(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func awaitCondition(t *testing.T, description string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func startQueue(t *testing.T, repo string) (context.CancelFunc, func() error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		err = engine.RunOnce(ctx, repo)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return cancel, func() error { <-done; return err }
}

func TestParallelWorkAndSerialMerges(t *testing.T) {
	repo, gates := gatedProject(t)
	git(t, repo, "switch", "main")
	git(t, repo, "branch", "design")
	run(t, repo, "submit", "--branch", "main", "alpha")
	_, wait := startQueue(t, repo)
	awaitCondition(t, "alpha working", func() bool { return hasGate(gates, "work-alpha") })
	run(t, repo, "submit", "--branch", "main", "bravo")
	awaitCondition(t, "bravo working alongside alpha", func() bool { return hasGate(gates, "work-bravo") })
	run(t, repo, "submit", "--branch", "design", "charlie")

	// Move both targets so every landing has a distinct commit to validate.
	git(t, repo, "commit", "--allow-empty", "-m", "concurrent change")
	git(t, repo, "branch", "-f", "design", "main")
	time.Sleep(650 * time.Millisecond)
	if hasGate(gates, "work-charlie") {
		t.Fatal("a third task exceeded the default work limit")
	}

	if err := config.SaveParallel(repo, 1); err != nil {
		t.Fatal(err)
	}
	signalGate(t, gates, "allow-bravo")
	awaitCondition(t, "bravo in merge checks", func() bool { return hasGate(gates, "merge-bravo") })
	time.Sleep(650 * time.Millisecond)
	if hasGate(gates, "work-charlie") {
		t.Fatal("the worker ignored the reduced limit")
	}
	if err := config.SaveParallel(repo, 2); err != nil {
		t.Fatal(err)
	}
	awaitCondition(t, "charlie working during bravo's merge", func() bool { return hasGate(gates, "work-charlie") })
	signalGate(t, gates, "allow-alpha")
	signalGate(t, gates, "allow-charlie")
	awaitCondition(t, "both remaining tasks ready to merge", func() bool {
		s := snap(t, repo)
		return taskNamed(t, s, "alpha").Status == "merge_pending" && taskNamed(t, s, "charlie").Status == "merge_pending"
	})
	time.Sleep(350 * time.Millisecond)
	if hasGate(gates, "overlap") || hasGate(gates, "merge-charlie") || hasGate(gates, "merge-alpha") {
		t.Fatal("second merge started while bravo still held the project merge slot")
	}
	signalGate(t, gates, "allow-merges")
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	s := snap(t, repo)
	for _, task := range s.Tasks {
		if task.Status != "complete" || countStatus(s, task.ID, "delivered") != 1 || !hasGate(gates, "merge-"+task.Prompt) {
			t.Fatalf("unexpected delivery for %s: %s", task.Prompt, task.Status)
		}
		if got := git(t, repo, "show", task.TargetBranch+":"+task.Prompt+".txt"); got != task.Prompt {
			t.Fatalf("landed contents %q, want %q", got, task.Prompt)
		}
	}
	if hasGate(gates, "overlap") || git(t, repo, "branch", "--show-current") != "main" || git(t, repo, "status", "--porcelain") != "" {
		t.Fatal("merges overlapped or left the checkout in an unexpected state")
	}
}

func TestRestartWithParallelWorkInFlight(t *testing.T) {
	repo, gates := gatedProject(t)
	for _, name := range []string{"alpha", "bravo"} {
		run(t, repo, "submit", "--branch", "main", name)
	}
	cancel, wait := startQueue(t, repo)
	awaitCondition(t, "both work commands running", func() bool {
		return hasGate(gates, "work-alpha") && hasGate(gates, "work-bravo")
	})
	cancel()
	if err := wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopping worker: %v", err)
	}
	for _, gate := range []string{"allow-alpha", "allow-bravo", "allow-merges"} {
		signalGate(t, gates, gate)
	}
	_, wait = startQueue(t, repo)
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	for _, task := range snap(t, repo).Tasks {
		if task.Status != "complete" || task.NeedsInput {
			t.Fatalf("task %s did not resume after restart: %+v", task.Prompt, task.Parent)
		}
	}
}
