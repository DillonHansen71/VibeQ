package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

const (
	// FaultAfterRefUpdate stops after the branch ref moves and before delivery is recorded.
	FaultAfterRefUpdate = "after_ref_update"
	// FaultBeforeRefUpdate stops after the merge-attempt row is committed and before the ref moves.
	FaultBeforeRefUpdate = "before_ref_update"
	// FaultMoveTipBeforeCAS moves the target tip once, so the compare-and-swap fails and the landing is rebuilt.
	FaultMoveTipBeforeCAS = "move_tip_before_cas"
	// FaultAfterRoute stops after routing is committed and before any subtask harness starts.
	FaultAfterRoute = "after_route"
)

var (
	ErrFaultInjected = errors.New("fault injected")
	errBlocked       = errors.New("needs input")
	errRetry         = errors.New("retry phase")
	errQueueBusy     = errors.New("queue busy")
	errIdle          = errors.New("idle")
)

// Submit queues a prompt in the selected mode.
func Submit(repo, branch, prompt, check, mode string) (string, error) {
	mode, err := config.ParseMode(mode)
	if err != nil {
		return "", err
	}
	top, err := gitx.Top(repo)
	if err != nil {
		return "", err
	}
	if err := config.Ensure(top); err != nil {
		return "", err
	}
	cfg, err := config.Load(top)
	if err != nil {
		return "", err
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", fmt.Errorf("prompt is empty")
	}
	if branch == "" {
		branch, err = gitx.CurrentBranch(top)
		if err != nil {
			branches, berr := gitx.Branches(top)
			if berr != nil || len(branches) == 0 {
				return "", fmt.Errorf("could not choose a target branch")
			}
			branch = branches[0]
		}
	}
	if err := gitx.BranchExists(top, branch); err != nil {
		return "", err
	}
	base, err := gitx.RevParse(top, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	check = strings.TrimSpace(check)
	if err := cfg.ApplyTeam(); err != nil {
		return "", err
	}
	if len(cfg.Commands.Work) == 0 {
		return "", fmt.Errorf("config commands.work is required")
	}
	if mode != config.VibeMax && (len(cfg.Commands.Review) == 0 || (len(cfg.Commands.Acceptance) == 0 && check == "")) {
		return "", fmt.Errorf("config commands.work, commands.review, and commands.acceptance are required")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	st, err := store.Open(top)
	if err != nil {
		return "", err
	}
	defer st.Close()
	id := store.NewID()
	err = st.InsertParent(store.Parent{
		ID:             id,
		Prompt:         prompt,
		Mode:           mode,
		TargetBranch:   branch,
		Status:         "queued",
		Profile:        cfg.Profile.Name,
		BaseCommit:     base,
		ConfigSnapshot: string(raw),
		SubmittedCheck: &check,
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Run executes queued work and requested merges until ctx is cancelled or stopWhenIdle requests a handoff.
func Run(ctx context.Context, repo string, stopWhenIdle func() bool) error {
	return loop(ctx, repo, true, stopWhenIdle)
}

// RunOnce executes currently runnable work, then returns.
func RunOnce(ctx context.Context, repo string) error {
	return loop(ctx, repo, false, nil)
}

func loop(ctx context.Context, repo string, forever bool, stopWhenIdle func() bool) error {
	top, err := gitx.Top(repo)
	if err != nil {
		return err
	}
	if err := config.Ensure(top); err != nil {
		return err
	}
	st, err := store.Open(top)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := reconcile(st, top); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		did, err := tick(ctx, st, top)
		if err != nil {
			return err
		}
		if did {
			continue
		}
		if !forever || (stopWhenIdle != nil && stopWhenIdle()) {
			return nil
		}
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func tick(ctx context.Context, st *store.Store, repo string) (bool, error) {
	if in, ok, err := st.NextRepair(); err != nil {
		return false, err
	} else if ok {
		return true, processRepair(ctx, st, repo, in)
	}
	if err := resumeCheckoutMerges(st, repo); err != nil {
		return false, err
	}
	dispatched, err := dispatchDue(st, repo)
	if err != nil {
		return false, err
	}
	if dispatched {
		return true, nil
	}
	task, ok, err := st.NextActionable()
	if err != nil {
		return false, err
	}
	if ok {
		err := advancePipeline(ctx, st, repo, task)
		if errors.Is(err, errIdle) {
			// A parent can be running while its children wait on a merge.
		} else if errors.Is(err, errBlocked) {
			return true, nil
		} else if errors.Is(err, ErrFaultInjected) {
			return false, err
		} else if err != nil {
			_ = block(st, task.ID, "work", "work", err.Error(), "")
			log.Printf("task %s: %v", task.ID, err)
			return true, nil
		} else {
			return true, nil
		}
	}
	task, ok, err = st.NextMerge()
	if err != nil {
		return false, err
	}
	if ok {
		err = advanceMerge(ctx, st, repo, task)
		if errors.Is(err, errQueueBusy) {
			return false, nil
		}
		if errors.Is(err, ErrFaultInjected) || errors.Is(err, errBlocked) {
			if errors.Is(err, ErrFaultInjected) {
				return false, err
			}
			return true, nil
		}
		if err != nil {
			_ = block(st, task.ID, "merge", "merge", err.Error(), "")
			log.Printf("merge %s: %v", task.ID, err)
			return true, nil
		}
		return true, nil
	}
	sub, ok, err := st.NextSubtaskMerge()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	parent, err := st.GetParent(sub.ParentID)
	if err != nil {
		return false, err
	}
	err = advanceSubtaskMerge(ctx, st, repo, parent, sub)
	if errors.Is(err, errQueueBusy) {
		return false, nil
	}
	if errors.Is(err, ErrFaultInjected) {
		return false, err
	}
	if errors.Is(err, errBlocked) {
		return true, nil
	}
	if err != nil {
		_ = blockSub(st, sub, "merge", "merge", err.Error(), "")
		log.Printf("merge %s: %v", sub.ID, err)
		return true, nil
	}
	return true, nil
}

func reconcile(st *store.Store, repo string) error {
	open, err := st.OpenMergeAttempts()
	if err != nil {
		return err
	}
	for _, att := range open {
		tip, err := gitx.RevParse(repo, "refs/heads/"+att.Branch)
		if err != nil {
			return err
		}
		anc, err := gitx.IsAncestor(repo, att.LandingCommit, tip)
		if err != nil {
			return err
		}
		if anc {
			if att.SubtaskID != "" {
				if err := st.FinalizeSubtask(att.ID, att.SubtaskID, att.ParentID, att.LandingCommit); err != nil {
					return err
				}
			} else if err := st.FinalizeDelivery(att.ID, att.ParentID, att.LandingCommit); err != nil {
				return err
			}
			log.Printf("finalized delivery %s at %s", att.ParentID, short(att.LandingCommit))
			continue
		}
		if tip == att.ExpectedCommit {
			parent, err := st.GetParent(att.ParentID)
			if err != nil {
				return err
			}
			// An undelivered attempt from the previous schema may contain only
			// the last harness commit. Rebuild it while the expected tip still holds.
			if parent.SubmittedCheck == nil {
				if err := st.MarkRebuild(att.ID, att.Branch); err != nil {
					return err
				}
			}
			if att.SubtaskID != "" {
				if err := st.RearmSubtaskMerge(att.SubtaskID); err != nil {
					return err
				}
			} else if err := st.RearmMerge(att.ParentID); err != nil {
				return err
			}
			continue
		}
		if err := st.MarkAmbiguous(att.ID, att.Branch); err != nil {
			return err
		}
		summary := "target branch moved and delivery is ambiguous"
		evidence := fmt.Sprintf("expected %s\nlanding %s\ntip %s", att.ExpectedCommit, att.LandingCommit, tip)
		var berr error
		if att.SubtaskID != "" {
			sub, err := st.GetSubtask(att.SubtaskID)
			if err != nil {
				return err
			}
			berr = blockSub(st, sub, "merge", "merge", summary, evidence)
		} else {
			berr = block(st, att.ParentID, "merge", "merge", summary, evidence)
		}
		if berr != nil && !errors.Is(berr, errBlocked) {
			return berr
		}
	}
	if err := st.InterruptRunningPhases(); err != nil {
		return err
	}
	return st.ReleaseOrphanQueues()
}

func advancePipeline(ctx context.Context, st *store.Store, repo string, task store.Parent) error {
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	if task.Status == "queued" {
		if err := st.SetStatus(task.ID, "running"); err != nil {
			return err
		}
		task.Status = "running"
	}
	if !task.Routed {
		if err := routeTask(ctx, st, repo, task, cfg); err != nil {
			return err
		}
		if FaultToken(repo) == FaultAfterRoute {
			log.Printf("fault injection after route for %s", task.ID)
			return ErrFaultInjected
		}
		task, err = st.GetParent(task.ID)
		if err != nil {
			return err
		}
	}
	subs, err := st.ListSubtasks(task.ID)
	if err != nil {
		return err
	}
	approved, err := st.ApprovedPlan(task.ID)
	if err != nil {
		return err
	}
	if approved == "" && task.CandidateCommit == "" {
		// An upgraded task may already have dispatched work under the older
		// checklist workflow. Its existing routing is no longer a draft.
		started, err := st.PhasePassed(task.ID, "checklist")
		if err != nil {
			return err
		}
		for _, sub := range subs {
			if sub.Status != "queued" || sub.BaseCommit != "" {
				started = true
				break
			}
		}
		if !started {
			return proposePlan(ctx, repo, st, task, cfg, subs)
		}
	}
	task.Plan = approved
	if task.Mode == config.Vibing {
		if err := saveChecklist(st, task, childlessConfig(task, cfg)); err != nil {
			return err
		}
	}
	if len(subs) > 0 {
		return advanceSubtasks(ctx, st, repo, task, cfg)
	}
	cfg = childlessConfig(task, cfg)
	if err := applySinglePlan(st, &task, &cfg); err != nil {
		return err
	}
	if work := findProfile(cfg, task.Profile).Work; len(work) > 0 {
		cfg.Commands.Work = work
	}
	if task.CandidateCommit == "" {
		commit, ok, err := st.PassedCommit(task.ID, "work")
		if err != nil {
			return err
		}
		if ok {
			task.CandidateCommit = commit
			if err := st.SetCandidate(task.ID, commit); err != nil {
				return err
			}
		}
	}
	if task.CandidateCommit == "" {
		if err := runUntil(ctx, func() error { return runWork(ctx, st, repo, task, cfg) }); err != nil {
			return err
		}
		updated, err := st.GetParent(task.ID)
		if err != nil {
			return err
		}
		task.CandidateCommit = updated.CandidateCommit
	}
	if task.Mode == config.VibeMax {
		if err := st.SkipPhases(task.ID, "", task.CandidateCommit, "model_review", "acceptance"); err != nil {
			return err
		}
		return st.ReadyToMerge(task.ID, "", true)
	}
	reviewed, ok, err := st.PassedCommit(task.ID, "model_review")
	if err != nil {
		return err
	}
	if !ok || reviewed != task.CandidateCommit {
		if err := runReview(ctx, st, repo, task, cfg); err != nil {
			return err
		}
	}
	accepted, ok, err := st.PassedCommit(task.ID, "acceptance")
	if err != nil {
		return err
	}
	if !ok || accepted != task.CandidateCommit {
		if err := runAcceptance(ctx, st, repo, task, cfg, paths.Worktree(repo, "work-"+task.ID), task.CandidateCommit, "acceptance"); err != nil {
			return err
		}
	}
	return st.ReadyToMerge(task.ID, "", cfg.AutoMerge)
}

func runUntil(ctx context.Context, fn func() error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn()
		if errors.Is(err, errRetry) {
			continue
		}
		return err
	}
}

func childlessConfig(task store.Parent, cfg config.Config) config.Config {
	if task.SubmittedCheck != nil && *task.SubmittedCheck != "" {
		cfg.Commands.Acceptance = []string{"sh", "-c", *task.SubmittedCheck}
	}
	return cfg
}

func saveChecklist(st *store.Store, task store.Parent, cfg config.Config) error {
	passed, err := st.PhasePassed(task.ID, "checklist")
	if err != nil {
		return err
	}
	if passed {
		return nil
	}
	outcome := store.Criterion{
		ID: store.NewID(), ParentID: task.ID, Kind: "outcome",
		Text: task.Prompt, Hash: store.Hash(task.Prompt),
	}
	accText := strings.Join(cfg.Commands.Acceptance, " ")
	acc, _ := json.Marshal(cfg.Commands.Acceptance)
	acceptance := store.Criterion{
		ID: store.NewID(), ParentID: task.ID, Kind: "acceptance",
		Text: accText, Hash: store.Hash(accText), Command: string(acc),
	}
	if err := st.InsertCriterion(outcome); err != nil {
		return err
	}
	if err := st.InsertCriterion(acceptance); err != nil {
		return err
	}
	return st.RecordPhase(store.PhaseAttempt{
		ParentID: task.ID, Phase: "checklist", Status: "passed",
		Evidence: "saved checklist",
	})
}

func runWork(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) error {
	wt := paths.Worktree(repo, "work-"+task.ID)
	if err := gitx.EnsureDetached(repo, wt, task.BaseCommit); err != nil {
		return err
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return err
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return err
	}
	if head != task.BaseCommit && !dirty {
		return passWork(st, task.ID, head, "adopted existing commit "+head, nil)
	}
	phaseID, err := st.BeginPhase(task.ID, "work", "")
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Work, phaseEnv(workEnv(envFor(task, head), task.Prompt, task.Plan), cfg, "work"), tasklog.Open(repo, task.ID, "Work"), cfg.Team.Worker(task.Profile, false), false)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", "", trim(out+"\n"+err.Error()), "", tokens)
		return retryOrBlock(st, task.ID, "work", "work", "work command failed", trim(out+"\n"+err.Error()))
	}
	dirty, err = gitx.Dirty(wt)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
		return err
	}
	if dirty {
		if err := gitx.CommitAll(wt, commitMessage(task.Prompt)); err != nil {
			_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
			return err
		}
	}
	head, err = gitx.Head(wt)
	if err != nil {
		return err
	}
	if head == task.BaseCommit {
		_ = st.FinishPhase(phaseID, "failed", head, "harness made no changes", "", tokens)
		return retryOrBlock(st, task.ID, "work", "work", "harness made no changes", trim(out))
	}
	return passWork(st, task.ID, head, "committed "+head+"\n"+trim(out), tokens, phaseID)
}

func passWork(st *store.Store, parentID, commit, evidence string, tokens *int, phaseID ...string) error {
	if len(phaseID) == 0 || phaseID[0] == "" {
		id, err := st.BeginPhase(parentID, "work", "")
		if err != nil {
			return err
		}
		phaseID = []string{id}
	}
	if err := st.FinishPhase(phaseID[0], "passed", commit, evidence, "", tokens); err != nil {
		return err
	}
	return st.SetCandidate(parentID, commit)
}

func runReview(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) error {
	wt := paths.Worktree(repo, "work-"+task.ID)
	if err := gitx.EnsureDetached(repo, wt, task.CandidateCommit); err != nil {
		return err
	}
	hash := store.Hash("model-review\n" + task.Prompt)
	phaseID, err := st.BeginPhase(task.ID, "model_review", hash)
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Review, phaseEnv(envFor(task, task.CandidateCommit), cfg, "validation"), tasklog.Open(repo, task.ID, "Review"), cfg.Team.For("review"), true)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", task.CandidateCommit, trim(out+"\n"+err.Error()), hash, tokens)
		return validationFailed(st, task, "", "model_review", "model review failed", trim(out+"\n"+err.Error()))
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return err
	}
	if dirty {
		_ = st.FinishPhase(phaseID, "failed", task.CandidateCommit, "model review changed the worktree\n"+trim(out), hash, tokens)
		return validationFailed(st, task, "", "model_review", "model review changed the worktree", trim(out))
	}
	return st.FinishPhase(phaseID, "passed", task.CandidateCommit, "reviewed "+task.CandidateCommit+"\n"+trim(out), hash, tokens)
}

func runAcceptance(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, worktree, commit, phase string) error {
	if err := gitx.EnsureDetached(repo, worktree, commit); err != nil {
		return err
	}
	accText := strings.Join(cfg.Commands.Acceptance, " ")
	hash := store.Hash(accText)
	if phase == "merge_acceptance" {
		ok, err := st.HasPassingEvidence(task.ID, "merge_acceptance", commit, hash)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		ok, err = st.HasPassingEvidence(task.ID, "acceptance", commit, hash)
		if err != nil {
			return err
		}
		if ok {
			return st.RecordPhase(store.PhaseAttempt{
				ParentID: task.ID, Phase: "merge_acceptance", Status: "passed",
				CriteriaHash: hash, CommitID: commit,
				Evidence: "reused acceptance evidence for " + commit,
			})
		}
	}
	phaseID, err := st.BeginPhase(task.ID, phase, hash)
	if err != nil {
		return err
	}
	out, tokens, err := execCmd(ctx, worktree, cfg.Commands.Acceptance, phaseEnv(envFor(task, commit), cfg, "validation"), tasklog.Open(repo, task.ID, phase))
	if err != nil {
		evidence := trim(fmt.Sprintf("candidate %s\n%s\n%s", commit, out, err.Error()))
		_ = st.FinishPhase(phaseID, "failed", commit, evidence, hash, tokens)
		return validationFailed(st, task, "", phase, "acceptance check failed", evidence)
	}
	return st.FinishPhase(phaseID, "passed", commit, "passed "+commit+"\n"+trim(out), hash, tokens)
}

func retryOrBlock(st *store.Store, parentID, phase, transition, summary, evidence string) error {
	cfg := retryLimit(st, parentID)
	n, err := st.FailedCount(parentID, phase)
	if err != nil {
		return err
	}
	if n > cfg {
		return block(st, parentID, phase, transition, summary, evidence)
	}
	log.Printf("task %s phase %s failed (%d/%d), retrying", parentID, phase, n, cfg+1)
	return errRetry
}

func retryLimit(st *store.Store, parentID string) int {
	p, err := st.GetParent(parentID)
	if err != nil {
		return 1
	}
	cfg, err := config.Parse(p.ConfigSnapshot)
	if err != nil {
		return 1
	}
	if cfg.RetryLimit < 0 {
		return 0
	}
	return cfg.RetryLimit
}

func block(st *store.Store, parentID, phase, transition, summary, evidence string) error {
	err := st.OpenInput(store.InputRequest{
		ParentID:          parentID,
		Phase:             phase,
		BlockedTransition: transition,
		Summary:           summary,
		Evidence:          evidence,
	})
	if err != nil {
		return err
	}
	log.Printf("needs input %s %s: %s", parentID, phase, summary)
	return errBlocked
}

func execCmd(ctx context.Context, dir string, argv []string, env []string, stream *tasklog.Writer) (string, *int, error) {
	return runCommand(ctx, dir, argv, env, stream, nil)
}

func runCommand(ctx context.Context, dir string, argv, env []string, stream *tasklog.Writer, inspectStderr func(string)) (string, *int, error) {
	defer stream.Close()
	if len(argv) == 0 {
		return "", nil, fmt.Errorf("empty command")
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var capture bytes.Buffer
	cmd.Stdout = io.MultiWriter(&capture, stream)
	cmd.Stderr = cmd.Stdout
	var stderr bytes.Buffer
	if inspectStderr != nil {
		cmd.Stderr = io.MultiWriter(&stderr, stream)
	}
	err := cmd.Run()
	if err != nil {
		fmt.Fprintf(stream, "\n%v\n", err)
	}
	text := capture.String()
	if inspectStderr != nil {
		detail := stderr.String()
		inspectStderr(detail)
		text = detail + text
	}
	tokens := parseTokens(text)
	if len(text) > 4000 {
		text = text[len(text)-4000:]
	}
	if err != nil {
		return text, tokens, err
	}
	return text, tokens, nil
}

func parseTokens(out string) *int {
	var n *int
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "VIBEQ_TOKENS=") {
			continue
		}
		var v int
		if _, err := fmt.Sscan(strings.TrimPrefix(line, "VIBEQ_TOKENS="), &v); err == nil {
			n = &v
		}
	}
	return n
}

func workEnv(env []string, prompt, plan string) []string {
	env = append(env, "VIBEQ_TASK_PROMPT="+prompt)
	if plan != "" {
		env = append(env, "VIBEQ_PROMPT="+prompt+"\n\nApproved plan\n"+plan)
	}
	return env
}

func envFor(task store.Parent, commit string) []string {
	return []string{
		"VIBEQ_PROMPT=" + task.Prompt,
		"VIBEQ_PLAN=" + task.Plan,
		"VIBEQ_MODE=" + task.Mode,
		"VIBEQ_TASK_ID=" + task.ID,
		"VIBEQ_BRANCH=" + task.TargetBranch,
		"VIBEQ_BASE=" + task.BaseCommit,
		"VIBEQ_COMMIT=" + commit,
	}
}

func commitMessage(prompt string) string {
	line := strings.TrimSpace(prompt)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	if line == "" {
		return "vibeq change"
	}
	r := []rune(line)
	if len(r) > 72 {
		line = string(r[:72])
	}
	return line
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 2000 {
		return s[len(s)-2000:]
	}
	return s
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// FaultToken is the trimmed contents of the repo fault file, or empty when it is absent.
func FaultToken(repo string) string {
	b, err := os.ReadFile(paths.Fault(repo))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func faultArmed(repo string) bool {
	return FaultToken(repo) == FaultAfterRefUpdate
}
