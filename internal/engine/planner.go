package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

// planWithHarness runs against the exact task revision in a disposable worktree.
// Native planners receive the same repository, history and discussion context
// as a project-supplied planner command.
func planWithHarness(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, commit, topic string, stream *tasklog.Writer) (string, error) {
	defer stream.Close()
	usage := map[string]int64{}
	defer recordUsage(st, task.ID, usage)
	history, err := st.RecentTaskSummaries(task.ID, task.TargetBranch)
	if err != nil {
		return "", err
	}
	dir := paths.Worktree(repo, "plan-"+task.ID)
	if err := gitx.EnsureDetached(repo, dir, commit); err != nil {
		return "", err
	}
	defer gitx.RemoveWorktree(repo, dir)
	instruction := "Use your built-in planning tool to develop a concrete implementation or repair plan. Inspect the repository. Do not implement changes. Respond to the latest feedback and return the proposed steps and verification in plain text.\n\nTask:\n" + task.Prompt + "\n\nRecent tasks on " + task.TargetBranch + ":\n" + history + "\n\n" + topic
	instruction = withInstructions(instruction, cfg.Prompts["plan"])
	argv := cfg.Commands.Plan
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if len(argv) == 0 {
		harness := cfg.Phases["planning"].Harness
		var assignment config.Assistant
		if cfg.Team != nil {
			assignment = cfg.Team.For("planning")
			harness = assignment.Assistant
		}
		if harness == "" || harness == "command" {
			harness = findProfile(cfg, task.Profile).Harness
		}
		if harness == "" || harness == "command" {
			if len(cfg.Commands.Work) > 0 {
				harness = filepath.Base(cfg.Commands.Work[0])
			}
			switch harness {
			case "claude", "codex", "agent", "grok", "cursor-agent", "opencode", "aider":
			default:
				for _, name := range config.Discover() {
					if _, err := exec.LookPath(name); err == nil {
						harness = name
						break
					}
				}
			}
		}
		assignment.Assistant = harness
		switch filepath.Base(harness) {
		case "codex":
			return codexPlan(ctx, dir, instruction, assignment, stream, usage)
		case "claude", "grok", "opencode":
			plan, err := runStructured(ctx, dir, assignment.Invocation(true), envFor(task, commit), instruction, stream, usage, assignment.Model)
			if err != nil {
				return "", err
			}
			if strings.TrimSpace(plan) == "" {
				return "", fmt.Errorf("%s returned an empty plan", harness)
			}
			return strings.TrimSpace(plan), nil
		case "agent":
			if cfg.Team != nil {
				argv = assignment.Invocation(true)
				break
			}
			argv = append([]string{harness, "--permission-mode", "plan"}, assignment.Options()...)
			argv = append(argv, "-p", instruction)
		case "cursor-agent":
			argv = assignment.Invocation(true)
		default:
			if cfg.Team != nil || harness == "aider" {
				argv = assignment.Invocation(true)
				break
			}
			return "", fmt.Errorf("configure commands.plan or select an installed planning harness in phases.planning.harness")
		}
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), phaseEnv(envFor(task, commit), cfg, "plan")...), "VIBEQ_TASK_CONTEXT="+history, "VIBEQ_PLAN_REQUEST="+instruction)
	cmd.Stdin = strings.NewReader(instruction)
	var stderr, stdout bytes.Buffer
	cmd.Stderr = io.MultiWriter(&stderr, stream)
	cmd.Stdout = io.MultiWriter(&stdout, stream)
	err = cmd.Run()
	if count := parseTokens(stdout.String() + "\n" + stderr.String()); count != nil {
		usage[cfg.Team.For("planning").Model] = int64(*count)
	}
	if err != nil {
		return "", fmt.Errorf("planner %s: %w: %s", argv[0], err, trim(stderr.String()))
	}
	var lines []string
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "VIBEQ_TOKENS=") && parseTokens(line) != nil {
			continue
		}
		lines = append(lines, line)
	}
	plan := strings.TrimSpace(strings.Join(lines, "\n"))
	if plan == "" {
		return "", fmt.Errorf("planner %s returned an empty plan", argv[0])
	}
	return plan, nil
}
