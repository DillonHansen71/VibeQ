package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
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
  *'--model opus'*) cat >> "$TEAM_CALLS"; echo '{"type":"result","modelUsage":{"actual-planner":{"inputTokens":4,"outputTokens":2}},"result":"Implement and test the requested change."}' ;;
  *'--permission-mode plan'*)
    cat >> "$TEAM_CALLS"
    if test -f needs-repair; then echo '{"type":"result","result":"Repair the UI","modelUsage":{"actual-reviewer":{"inputTokens":11}}}'; else echo '{"type":"result","result":"PASS","modelUsage":{"actual-reviewer":{"outputTokens":3}}}'; fi ;;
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
printf 'model: actual-codex\ntokens used\n1,234\n' >&2
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, phase := range []string{"plan", "work", "validation", "rework"} {
		if err := config.SavePrompt(repo, phase, "Instructions for "+phase); err != nil {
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
	if task.ModelTokens["actual-planner"] != 12 || task.ModelTokens["actual-reviewer"] != 14 {
		t.Fatalf("lost usage across plan, rejected review, repair, or retry: %v", task.ModelTokens)
	}
	if out := git(t, repo, "show", "main:design.txt"); !strings.Contains(out, "Instructions for work") {
		t.Fatal(out)
	}
	if out := git(t, repo, "show", "main:repair.txt"); !strings.Contains(out, "Repair the UI") || !strings.Contains(out, "Instructions for rework") {
		t.Fatal(out)
	}
	run(t, repo, "submit", "--mode", "vibing", "--branch", "main", "Add a backend feature")
	run(t, repo, "worker", "--once")
	general := taskNamed(t, snap(t, repo), "backend")
	if general.Profile != "general" || general.Status != "complete" || general.ModelTokens["actual-codex"] != 1234 {
		t.Fatal(general.Parent)
	}
	calls, err := os.ReadFile(logfile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Instructions for plan", "Instructions for validation", "--permission-mode plan --model opus --effort high", "acceptEdits --model sonnet --effort high", "--permission-mode plan --model sonnet --effort medium", "acceptEdits --model sonnet --effort medium", "codex exec --sandbox workspace-write -"} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("missing %q in %s", want, calls)
		}
	}
}

func TestGrokAndOpenCodeAssignmentsRun(t *testing.T) {
	repo := initRepo(t)
	run(t, repo, "init")
	if err := config.SaveTeam(repo, config.Team{"general": {Assistant: "opencode", Effort: "deep"}, "planning": {Assistant: "grok", Model: "planner", Effort: "xhigh"}}); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for name, script := range map[string]string{
		"opencode": `#!/bin/sh
set -eu
case "$*" in
  'run --agent plan --variant deep --format json') if grep -q VIBEQ_TRY;then exit 9;fi; text=PASS ;;
  'run --agent build --variant deep --format json') cat > task.txt; grep -q "VIBEQ_SUMMARY=" task.txt; grep -q "VIBEQ_TRY=" task.txt; grep -q "VIBEQ_NOTE=" task.txt; text='VIBEQ_SUMMARY=Wrote task.\nVIBEQ_TRY=Find your new task.\nVIBEQ_NOTE=Confirm the wording.' ;;
  'export ses_1') echo '{"messages":[{"info":{"id":"msg_1","providerID":"local","modelID":"builder"}}]}'; exit 0;;
  *) exit 2;;
esac
echo '{"type":"step_finish","sessionID":"ses_1","part":{"messageID":"msg_1","tokens":{"input":7,"output":3,"total":10}}}'
printf '{"type":"text","part":{"text":"%s"}}\n' "$text"
`,
		"grok": `#!/bin/sh
set -eu
test "$*" = '-p --permission-mode plan --model planner --effort xhigh --output-format streaming-messages-json --include-partial-messages'
cat >/dev/null
echo '{"type":"result","result":"Write the file","modelUsage":{"grok-resolved":{"inputTokens":6,"outputTokens":2,"cacheReadInputTokens":3}}}'
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run(t, repo, "submit", "--mode", "vibing", "--branch", "main", "Write a task file")
	run(t, repo, "worker", "--once")
	task := taskNamed(t, snap(t, repo), "Write a task")
	if g := task.Guidance(); len(g) != 1 || g[0].Try != "Find your new task." || g[0].Note != "Confirm the wording." || !strings.Contains(task.CheckLimit(), "Formatting") {
		t.Fatal(g, task.Checks())
	}
	if task.Status != "complete" || task.ModelTokens["local/builder"] != 20 || task.ModelTokens["grok-resolved"] != 11 {
		t.Fatalf("status %s, usage %v", task.Status, task.ModelTokens)
	}
}
