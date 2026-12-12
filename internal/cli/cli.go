package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"vibeq/internal/alerts"
	"vibeq/internal/bot"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tui"
	"vibeq/internal/update"
)

var errWorkerBusy = errors.New("worker already running")

// Run is the vibeQ entrypoint. It returns a process exit code.
func Run(args []string) int {
	repoFlag, rest := peelRepo(args)
	if len(rest) > 0 {
		switch rest[0] {
		case "mcp":
			return mcpCommand(repoFlag, rest[1:])
		case "version", "--version":
			if len(rest) != 1 {
				fmt.Fprintln(os.Stderr, "usage: vibeq version")
				return 1
			}
			fmt.Println("vibeq", update.Current())
			return 0
		case "update":
			return runUpdate(rest[1:])
		}
	}
	repo, err := resolveRepo(repoFlag)
	if len(rest) == 0 {
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(os.Stderr, usage)
			return 1
		}
		return runTUI(repo, false)
	}
	switch rest[0] {
	case "help", "-h", "--help":
		fmt.Fprint(os.Stdout, usage)
		return 0
	case "setup":
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if len(rest) != 1 || !term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintln(os.Stderr, "Open vibeq setup in a terminal to choose your assistants.")
			return 1
		}
		return runTUI(repo, true)
	case "init":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		if err := config.Ensure(repo); err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		fmt.Printf("initialized %s · open vibeq setup to choose your assistants\n", paths.Dir(repo))
		return 0
	case "manage", "pr", "publish", "verify", "start", "after", "history", "discussion", "batches", "inbox", "queue", "overlaps", "assistants", "show", "events", "recap", "reply", "accept", "propose", "diff", "request-changes":
		if err == nil {
			err = delegation(repo, rest[0], rest[1:])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq %s: %v\n", rest[0], err)
			return 1
		}
		return 0
	case "batch", "start-batch":
		if err == nil {
			err = batchCommand(repo, rest[0], rest[1:])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq %s: %v\n", rest[0], err)
			return 1
		}
		return 0
	case "submit":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return submit(repo, rest[1:])
	case "worker":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return worker(repo, rest[1:])
	case "merge":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return merge(repo, rest[1:])
	case "approve", "revise":
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return planResponse(repo, rest[0], rest[1:])
	case "retry":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return retry(repo, rest[1:])
	case "status":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return status(repo, rest[1:])
	case "schedule":
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
			return 1
		}
		return schedule(repo, rest[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n%s", rest[0], usage)
		return 1
	}
}

func submit(repo string, args []string) int {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	mode := fs.String("mode", config.Vibing, "vibes, vibing, or vibe-maxing")
	branch := fs.String("branch", "", "target branch")
	check := fs.String("check", "", "acceptance command")
	priority := fs.String("priority", "normal", "high, normal or low")
	assign := fs.String("assign", "", "use auto or a configured work profile")
	delivery := fs.String("deliver", "", "local, review or github")
	follow := fs.String("follow-up", "", "reference an earlier request and use its destination")
	var after []string
	fs.Func("after", "wait for a task to merge (repeat for more)", func(value string) error {
		after = append(after, strings.Split(value, ",")...)
		return nil
	})
	requester := fs.String("from", "", "requester label")
	key := fs.String("request-id", "", "retry key scoped to the requester")
	later := fs.Bool("backlog", false, "save for later")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq submit: %v\n", err)
		return 1
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	id, err := engine.SubmitRequest(repo, engine.Request{Priority: *priority, Branch: *branch, Prompt: prompt, Check: *check, Mode: *mode, Requester: *requester, RequestID: *key, Backlog: *later, Assign: *assign, Delivery: *delivery, After: after, FollowUp: *follow})
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq submit: %v\n", err)
		return 1
	}
	fmt.Println(id)
	return 0
}

func planResponse(repo, action string, args []string) int {
	var feedback string
	switch action {
	case "approve":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "usage: vibeq approve <task>")
			return 1
		}
	case "revise":
		if len(args) < 2 || strings.TrimSpace(strings.Join(args[1:], " ")) == "" {
			fmt.Fprintln(os.Stderr, "usage: vibeq revise <task> <requested changes>")
			return 1
		}
		feedback = strings.TrimSpace(strings.Join(args[1:], " "))
	}
	if err := config.EnsureStorage(repo); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	st, err := store.Open(repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	if err := st.RespondPlan(args[0], "", feedback); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("Plan response saved for", args[0])
	return 0
}

func worker(repo string, args []string) int {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	once := fs.Bool("once", false, "run current work and exit")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq worker: %v\n", err)
		return 1
	}
	lock, err := holdLock(repo)
	if errors.Is(err, errWorkerBusy) {
		if *once {
			fmt.Fprintln(os.Stderr, "worker already running")
			return 1
		}
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq worker: %v\n", err)
		return 1
	}
	defer lock.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var runErr error
	if *once {
		runErr = engine.RunOnce(ctx, repo)
	} else {
		// A running executable keeps its old inode across atomic replacement.
		// Hand off only between jobs, after closing the store in engine.Run.
		path, pathErr := update.Executable()
		original, statErr := os.Stat(path)
		replaced := func() bool {
			if pathErr != nil || statErr != nil {
				return false
			}
			current, err := os.Stat(path)
			return err == nil && !os.SameFile(current, original)
		}
		serviceCtx, stopService := context.WithCancel(ctx)
		var services sync.WaitGroup
		services.Go(func() { bot.RunManaged(serviceCtx, repo) })
		services.Go(func() { alerts.Run(serviceCtx, repo) })
		runErr = engine.Run(ctx, repo, replaced)
		stopService()
		services.Wait()
		if runErr == nil && ctx.Err() == nil {
			// The worker lock is close-on-exec. The new process reacquires it.
			runErr = syscall.Exec(path, []string{path, "--repo", repo, "worker"}, os.Environ())
		}
	}
	if errors.Is(runErr, engine.ErrFaultInjected) {
		fmt.Fprintf(os.Stderr, "fault: %s\n", engine.FaultToken(repo))
		os.Exit(75)
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		fmt.Fprintf(os.Stderr, "vibeq worker: %v\n", runErr)
		return 1
	}
	return 0
}

func merge(repo string, args []string) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: vibeq merge <task>")
		return 1
	}
	if err := config.Ensure(repo); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq merge: %v\n", err)
		return 1
	}
	st, err := store.Open(repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq merge: %v\n", err)
		return 1
	}
	defer st.Close()
	if err := st.RequestMerge(args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq merge: %v\n", err)
		return 1
	}
	fmt.Printf("merge requested for %s\n", args[0])
	return 0
}

func retry(repo string, args []string) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: vibeq retry <task>")
		return 1
	}
	if err := config.Ensure(repo); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq retry: %v\n", err)
		return 1
	}
	st, err := store.Open(repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq retry: %v\n", err)
		return 1
	}
	defer st.Close()
	if err := st.ResolveRetry(args[0]); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq retry: %v\n", err)
		return 1
	}
	fmt.Printf("retrying %s\n", args[0])
	return 0
}

func schedule(repo string, args []string) int {
	if len(args) == 0 || args[0] != "add" {
		fmt.Fprintln(os.Stderr, "usage: vibeq schedule add [--mode vibes|vibing|vibe-maxing] [--branch name] [--timezone name] [--missed skip] [--name text] <prompt>")
		return 1
	}
	fs := flag.NewFlagSet("schedule add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	mode := fs.String("mode", config.Vibing, "vibes, vibing, or vibe-maxing")
	branch := fs.String("branch", "", "target branch")
	tz := fs.String("timezone", "UTC", "timezone")
	missed := fs.String("missed", "skip", "missed-run policy")
	name := fs.String("name", "schedule", "schedule name")
	if err := fs.Parse(args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
		return 1
	}
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" {
		fmt.Fprintln(os.Stderr, "vibeq schedule: prompt is empty")
		return 1
	}
	if err := config.Ensure(repo); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
		return 1
	}
	if *branch == "" {
		var err error
		*branch, err = gitx.CurrentBranch(repo)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
			return 1
		}
	}
	if err := gitx.BranchExists(repo, *branch); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
		return 1
	}
	st, err := store.Open(repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
		return 1
	}
	defer st.Close()
	selectedMode, err := config.ParseMode(*mode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	id := store.NewID()
	if err := st.InsertSchedule(store.Schedule{
		ID:           id,
		Name:         *name,
		Prompt:       prompt,
		TargetBranch: *branch,
		Mode:         selectedMode,
		Timezone:     *tz,
		MissedRun:    *missed,
		NextRun:      store.Now(),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq schedule: %v\n", err)
		return 1
	}
	fmt.Printf("schedule %s on %s\n", id, *branch)
	return 0
}

func status(repo string, args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print json")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq status: %v\n", err)
		return 1
	}
	if err := config.Ensure(repo); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq status: %v\n", err)
		return 1
	}
	st, err := store.Open(repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq status: %v\n", err)
		return 1
	}
	defer st.Close()
	snap, err := st.Snapshot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq status: %v\n", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(snap); err != nil {
			fmt.Fprintf(os.Stderr, "vibeq status: %v\n", err)
			return 1
		}
		return 0
	}
	if len(snap.Tasks) == 0 {
		fmt.Println("no tasks")
		return 0
	}
	for _, task := range snap.Tasks {
		mark := task.Status
		if task.NeedsInput {
			mark = "needs input"
		}
		if task.WaitingForAssistant || task.Hosted() {
			mark = task.Progress()
		}
		if task.Manageable() && task.Priority != "normal" {
			mark += " · " + task.Priority
		}
		fmt.Printf("%s  %-14s  %s  %s\n", task.ID, mark, task.TargetBranch, oneLine(task.Prompt))
		for _, in := range snap.Inputs {
			if in.ParentID == task.ID {
				if activity := in.WorkerActivity(); activity != "" {
					fmt.Println(" ", activity)
					continue
				}
				if last := in.LastTurn(); last.Role == "assistant" {
					fmt.Println(" ", last.Message)
					if last.Proposal != "" {
						fmt.Println("  Proposed next step ·", last.Proposal)
					}
					fmt.Println("  Open the task in VibeQ and press Enter to reply.")
					continue
				}
				fmt.Println(" ", in.Summary)
				if in.Evidence != "" {
					fmt.Println(in.Evidence)
				}
				if in.Phase == "plan" || in.BlockedTransition == "rework_plan" {
					id := task.ID
					if in.SubtaskID != "" {
						id = in.SubtaskID
					}
					fmt.Printf("  vibeq approve %s or vibeq revise %s <changes>\n", id, id)
				} else if in.IsCheckoutBlock() {
					fmt.Println(" ", in.RecoveryHint())
				} else {
					id := task.ID
					if in.SubtaskID != "" {
						id = in.SubtaskID
					}
					fmt.Printf("  %s Run vibeq retry %s.\n", in.RecoveryHint(), id)
				}
			}
		}

	}
	return 0
}

func runTUI(repo string, setup bool) int {
	if err := config.Ensure(repo); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
		return 1
	}
	reader, err := store.Open(repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
		return 1
	}
	defer reader.Close()
	startWorker(repo)
	model := tui.NewWithReader(repo, reader)
	if setup || config.NeedsSetup(repo) {
		model.OpenSetup()
	}
	prog := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
		return 1
	}
	return 0
}

func startWorker(repo string) {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
		return
	}
	logf, err := os.OpenFile(paths.Log(repo), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibeq: %v\n", err)
		return
	}
	cmd := exec.Command(exe, "--repo", repo, "worker")
	cmd.Stdin = nil
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		logf.Close()
		fmt.Fprintf(os.Stderr, "vibeq: worker: %v\n", err)
		return
	}
	logf.Close()
}

func holdLock(repo string) (*os.File, error) {
	if err := os.MkdirAll(paths.Dir(repo), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(paths.Lock(repo), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errWorkerBusy
	}
	if err := f.Truncate(0); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := fmt.Fprintf(f, "%d\n", os.Getpid()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func peelRepo(args []string) (string, []string) {
	var repo string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--repo" && i+1 < len(args):
			repo = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--repo="):
			repo = strings.TrimPrefix(args[i], "--repo=")
		default:
			rest = append(rest, args[i:]...)
			return repo, rest
		}
	}
	return repo, rest
}

func resolveRepo(flag string) (string, error) {
	if flag == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return gitx.Top(wd)
	}
	return gitx.Top(flag)
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

const usage = `vibeq manages agent changes on a local git branch.

  vibeq                              open the TUI
  vibeq setup                        choose assistants, models, and effort
  vibeq mcp [--help]                 connect a bot to this project
  vibeq version                      print the installed version and revision
  vibeq update [--check] [--channel stable|main]
  vibeq init                         discover the repo and write .vibeq/config.json
  vibeq submit [--mode vibes|vibing|vibe-maxing] [--branch name] [--check cmd]
               [--assign auto|profile] [--deliver local|review|github] [--backlog] [--priority high|normal|low]
               [--after task] [--follow-up task] [--from name] [--request-id key] <prompt>
  vibeq start <task>                 start a saved request
  vibeq batch [--preview] [--ordered] [--backlog] [--json] [--branch name] [--mode mode]
              [--assign role] [--priority level] [--after task] [--deliver choice] [--project-merge]
              [--from name] [--request-id key] [--stdin | <request> ...]
  vibeq manage <task> pause|resume|cancel|restore
  vibeq manage <task> priority high|normal|low
  vibeq manage <task> assign auto|project|role
  vibeq start-batch <batch-id>       start the remaining saved requests in a batch
  vibeq pr <task> <url> [state]      link a pull request or report its status locally
  vibeq pr sync [task [url]]         refresh GitHub reviews, checks and comments
  vibeq pr revise <task> <url> <changes>   ask an assistant to update an open PR
  vibeq pr keep <task> <url> <revision>    set the draft aside and keep tracking the PR
  vibeq pr diff <task> <url>               preview outside edits to a VibeQ PR
  vibeq pr recheck <task> <url> <revision> trust edits and run configured checks
  vibeq pr merge <task> <url> <base> <head> [merge|squash|rebase]
                                     merge one approved GitHub PR after checks
  vibeq publish <decision>           authorize this exact revision for GitHub
  vibeq verify <decision>            recheck a GitHub merge
  vibeq history [--json] [--file path] [--from requester] [--by assistant] [--branch name]
                [--since date] [--before date] [--area name] [words]
  vibeq propose <decision> [details] prepare a private fix for a local conflict
  vibeq diff <decision>              compare a proposed fix with both changes
  vibeq events [--json] [--from name] [--after cursor] [--limit count] [--wait 30s] [task]
                                     follow project activity across reconnects
  vibeq recap [--json] [--after cursor | --mark-seen cursor]
  vibeq discussion [--json] <timeline number>   read a saved discussion
  vibeq batches [--json] [batch-id]  list batches or see the cards in one batch
  vibeq inbox [--json] [--batch id]  see pending decisions
  vibeq queue [--json] [--batch id]  see local merge order, PRs and dependencies
  vibeq assistants [--json]          see assistant limits, active calls and waits
  vibeq overlaps [--json] [task]     find pending changes to the same files
  vibeq after <task> <task...>       set prerequisites before work starts
  vibeq after <task> --clear         remove prerequisites before work starts
  vibeq show [--json] [--wait 30s] <task>   get a concise task update
  vibeq reply <decision> <message>   discuss a question from the inbox
  vibeq request-changes <decision> <changes>   revise a local change before merge
  vibeq accept <decision>            accept the displayed proposal or merge
  vibeq worker [--once]              run phases and merges outside the TUI
  vibeq merge <task>                 ask the worker to land a verified task
  vibeq approve <task>               approve an implementation or repair plan
  vibeq revise <task> <changes>      discuss changes to a proposed plan
  vibeq retry <task>                 resume a task that needs input
  vibeq schedule add [--mode vibes|vibing|vibe-maxing] [--branch name] [--timezone name] [--missed skip] <prompt>
  vibeq status [--json]

The TUI starts a worker in its own session. Closing the TUI leaves that worker running.
Use /setup to choose which assistant does each job.
Acceptance checks are deterministic commands. Set one with --check or /check.
`
