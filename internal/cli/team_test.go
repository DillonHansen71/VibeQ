package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/paths"
)

// Exercise the shipped example with recording stand-ins for the two
// authenticated CLIs. A prose rejection from a successful CLI must block.
func TestTeamExampleRoutesAndRunsEachAssignment(t *testing.T) {
	repo := initRepo(t)
	run(t, repo, "init")
	example, err := os.ReadFile("../../docs/examples/claude-frontend/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config(repo), example, 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	logfile := filepath.Join(bin, "calls")
	t.Setenv("TEAM_CALLS", logfile)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for name, script := range map[string]string{
		"claude": `#!/bin/sh
set -eu
printf 'claude %s\n' "$*" | cut -c1-75 >> "$TEAM_CALLS"
case "$*" in
  *'--model opus'*) echo '{"type":"result","result":"Implement and test the requested change."}' ;;
  *'--permission-mode plan'*)
    cat >/dev/null
    if test -f needs-repair; then echo '{"type":"result","result":"Repair the UI"}'; else echo '{"type":"result","result":"PASS"}'; fi ;;
  *'--effort high'*) cat > design.txt; touch needs-repair; echo '{"type":"result","result":"Wrote UI"}' ;;
  *'--effort medium'*) cat > repair.txt; rm needs-repair; echo '{"type":"result","result":"Repaired UI"}' ;;
  *) exit 1 ;;
esac
`,
		"codex": `#!/bin/sh
set -eu
echo "codex $*" >> "$TEAM_CALLS"
test "$1" = exec
cat > general.txt
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run(t, repo, "submit", "--mode", "vibing", "--branch", "main", "Design: Improve the navigation")
	// Later edits cannot change the assignments of this task.
	updated := strings.Replace(string(example), `"effort": "high"`, `"effort": "low"`, 1)
	if err := os.WriteFile(paths.Config(repo), []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "Design:")
	if task.Status != "complete" || task.Profile != "frontend" {
		t.Fatalf("design task: %+v", task.Parent)
	}
	if out := git(t, repo, "show", "main:repair.txt"); !strings.Contains(out, "Repair the UI") {
		t.Fatal(out)
	}
	run(t, repo, "submit", "--mode", "vibing", "--branch", "main", "Add a backend feature")
	run(t, repo, "worker", "--once")
	general := taskNamed(t, snap(t, repo), "backend")
	if general.Profile != "general" || general.Status != "complete" {
		t.Fatal(general.Parent)
	}
	calls, err := os.ReadFile(logfile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--permission-mode plan --model opus --effort high", "acceptEdits --model sonnet --effort high", "--permission-mode plan --model sonnet --effort medium", "acceptEdits --model sonnet --effort medium", "codex exec --sandbox workspace-write -"} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("missing %q in %s", want, calls)
		}
	}
}
