package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

// RefreshFixTargets annotates open proposals in place. Inspect the project
// at most once even if there are many pending repairs. This is a preview
// for the reviewer. Landing still verifies the exact versions under lock.
func RefreshFixTargets(repo string, snap store.Snapshot) (changed bool) {
	var branches map[string]string
	var heads map[string]string
	for i := range snap.Inputs {
		in := &snap.Inputs[i]
		if c := in.Conflict; c == nil || c.Resolution == "" || !in.AwaitingReply() {
			continue
		}
		if branches == nil {
			branches = make(map[string]string, len(snap.Tasks))
			for _, t := range snap.Tasks {
				branches[t.ID] = t.TargetBranch
			}
			heads, _ = gitx.BranchHeads(repo)
		}
		notice := ""
		if head := heads[branches[in.ParentID]]; head == "" {
			notice = "Unable to check the target branch. Check the project before approving this fix."
		} else if head != in.Conflict.Target {
			notice = "The project changed since this fix was prepared. Ask for an updated fix before approving."
		}
		changed = changed || notice != in.FixNotice
		in.FixNotice = notice
	}
	return changed
}

// Prepare one private proposal per request. A failure returns to the person
// who owns the decision. The worker never guesses a second resolution.
func proposeFix(ctx context.Context, st *store.Store, repo string, in store.InputRequest) error {
	if in.Conflict == nil {
		return errors.New("missing conflict details")
	}
	c := *in.Conflict
	c.Resolution = ""
	summary, err := buildFix(ctx, st, repo, in, &c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	evidence := ""
	if err != nil {
		c.Resolution = ""
		evidence = trim(err.Error())
		summary = "I couldn't prepare a safe fix. Review the activity and describe what to keep."
		var stopped *proposalError
		if errors.As(err, &stopped) {
			summary = stopped.message
		}
	} else {
		evidence = "Proposed resolution " + c.Resolution + " on " + c.Target
	}
	err = st.FinishFix(in, c, summary, evidence)
	if errors.Is(err, store.ErrDiscussionChanged) {
		return nil
	}
	return err
}

type proposalError struct {
	message string
	cause   error
}

func (e *proposalError) Error() string { return e.message + "\n" + e.cause.Error() }
func (e *proposalError) Unwrap() error { return e.cause }

func buildFix(ctx context.Context, st *store.Store, repo string, in store.InputRequest, c *store.ConflictInfo) (string, error) {
	task, err := st.GetParent(in.ParentID)
	if err != nil {
		return "", err
	}
	if task.Hosted() {
		return "", errors.New("use the pull request editor for this review")
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return "", err
	}
	task.Plan, err = st.ApprovedPlan(task.ID)
	if err != nil {
		return "", err
	}
	var sub *store.Subtask
	work, profile, base, candidate := task.ID, task.Profile, task.BaseCommit, task.CandidateCommit
	if in.SubtaskID != "" {
		part, err := st.GetSubtask(in.SubtaskID)
		if err != nil {
			return "", err
		}
		if part.ParentID != task.ID {
			return "", errors.New("the selected part changed")
		}
		sub = &part
		work, profile, base, candidate = part.ID, part.Profile, part.BaseCommit, part.CandidateCommit
	} else {
		cfg = childlessConfig(task, cfg)
		if err := applySinglePlan(st, &task, &cfg); err != nil {
			return "", err
		}
	}
	if c.Candidate != candidate || c.Base != base {
		return "", errors.New("the original change was replaced")
	}
	target, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return "", err
	}
	c.Target = target
	wt := paths.Worktree(repo, "fix-"+in.ID)
	defer gitx.RemoveWorktree(repo, wt)
	if err := gitx.EnsureDetached(repo, wt, target); err != nil {
		return "", err
	}
	pickErr := gitx.CherryPickCandidate(wt, base, candidate)
	var conflict *gitx.Conflict
	if pickErr != nil && !errors.As(pickErr, &conflict) {
		return "", pickErr
	}
	if conflict != nil {
		c.Paths = conflict.Paths
	}
	contextInfo := describeOverlap(st, repo, task.TargetBranch, c)
	if last := in.LastTurn(); last.Role == "user" {
		contextInfo += "\nThe person reviewing this fix asked: " + last.Message
	}
	if sub != nil {
		sub.Prompt += contextInfo
	} else {
		task.Prompt += contextInfo
	}
	envForCommit := func(commit string) []string {
		if sub != nil {
			return subEnv(task, *sub, commit)
		}
		return envFor(task, commit)
	}
	summary := "The changes now fit together without manual edits."
	if conflict != nil {
		summary, err = editConflict(ctx, st, repo, wt, task, in, cfg, profile, target, envForCommit(candidate))
		if err != nil {
			var stopped *proposalError
			if errors.As(err, &stopped) {
				return "", err
			}
			return "", &proposalError{"The assistant could not resolve the overlap. Describe what should happen in both versions.", err}
		}
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return "", err
	}
	checkWT := paths.Worktree(repo, "merge-"+work)
	defer gitx.RemoveWorktree(repo, checkWT)
	if head != target {
		if err := reviewResolution(ctx, st, repo, cfg, task, sub, target, head); err != nil {
			return "", &proposalError{"The reviewer could not confirm the proposed fix. Tell the assistant what to preserve.", err}
		}
	} else if task.Mode != config.VibeMax {
		if err := gitx.EnsureDetached(repo, checkWT, head); err != nil {
			return "", err
		}
		if err := reviewExact(ctx, st, repo, cfg, task, in.SubtaskID, checkWT, head, "conflict_review", "Conflict review", envForCommit(head)); err != nil {
			return "", err
		}
	}
	if err := checkFix(ctx, st, repo, checkWT, task, sub, cfg, head, envForCommit(head)); err != nil {
		return "", &proposalError{"The proposed fix failed this request's checks. What should the assistant change?", err}
	}
	if err := checkPriorChanges(ctx, st, repo, task, in.SubtaskID, c, head); err != nil {
		return "", &proposalError{"The proposed fix failed a check from an earlier request. Describe how to keep both changes.", err}
	}
	if latest, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch); err != nil || latest != target {
		return "", &proposalError{"The project changed while the assistant worked. Ask for a fresh proposal.", gitx.ErrTipMoved}
	}
	if err := gitx.PinResolution(repo, in.ID, head); err != nil {
		return "", err
	}
	c.Resolution = head
	return summary, nil
}

// Never route an unsuccessful proposal through the normal automatic repair
// budget. Another edit needs fresh guidance or an explicit request.
func checkFix(ctx context.Context, st *store.Store, repo, wt string, task store.Parent, sub *store.Subtask, cfg config.Config, commit string, env []string) error {
	argv, child := cfg.Commands.Acceptance, ""
	if sub != nil {
		argv, child = childAcceptance(task, cfg, *sub), sub.ID
	}
	run := func(phase string, cmd, vars []string) error {
		return recordedCheck(ctx, st, repo, task, child, wt, commit, phase, cmd, phaseEnv(vars, cfg, "validation"))
	}
	if err := run("conflict_check", argv, env); err != nil {
		return err
	}
	if sub == nil {
		return nil
	}
	remaining, err := st.RemainingRequired(task.ID)
	if err != nil || remaining > 1 {
		return err
	}
	criterion, ok, err := st.ParentCheck(task.ID)
	if err != nil {
		return err
	}
	if ok {
		if err := run("conflict_parent", []string{"sh", "-c", criterion.Text}, env); err != nil {
			return err
		}
	}
	if task.SubmittedCheck != nil && *task.SubmittedCheck != "" {
		return run("conflict_submitted", []string{"sh", "-c", *task.SubmittedCheck}, envFor(task, commit))
	}
	return nil
}

func editConflict(ctx context.Context, st *store.Store, repo, wt string, task store.Parent, in store.InputRequest, cfg config.Config, profile, target string, env []string) (string, error) {
	argv := repairCommand(cfg, profile)
	if len(argv) == 0 {
		return "", errors.New("choose a work assistant in /setup")
	}
	var id string
	var err error
	if in.SubtaskID != "" {
		id, err = st.BeginPhaseSub(task.ID, in.SubtaskID, "conflict_fix", "")
	} else {
		id, err = st.BeginPhase(task.ID, "conflict_fix", "")
	}
	if err != nil {
		return "", err
	}
	env = append(env, "VIBEQ_CONFLICT_FIX=1")
	for i, s := range env {
		if strings.HasPrefix(s, "VIBEQ_PROMPT=") {
			env[i] += "\nResolve this conflict only in the private checkout. Preserve both requests and remove conflict markers. If they disagree, leave the files unresolved. Do not publish. Finish with VIBEQ_SUMMARY= and one sentence explaining what you kept from each side."
		}
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, argv, phaseEnv(env, cfg, "rework"), tasklog.Open(repo, task.ID, "Propose a conflict fix"), cfg.Team.Worker(profile, true), "conflict")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	fail := func(reason error) (string, error) {
		if err := st.FinishPhase(id, "failed", "", trim(out+"\n"+reason.Error()), "", tokens); err != nil {
			return "", err
		}
		return "", reason
	}
	if err != nil {
		return fail(err)
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return fail(err)
	}
	if dirty {
		if err := gitx.CommitAll(wt, commitMessage(task.Prompt)); err != nil {
			return fail(err)
		}
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return fail(err)
	}
	if err := gitx.VerifyResolution(repo, target, head); err != nil {
		return fail(&proposalError{"The proposed fix still has conflicts or changed the wrong version. Describe another approach.", err})
	}
	if same, err := gitx.SameTree(repo, target, head); err != nil {
		return fail(err)
	} else if same {
		return fail(&proposalError{"The assistant left only the earlier version. Describe what to keep from the new change.", errors.New("no proposed change")})
	}
	if err := st.FinishPhase(id, "passed", head, trim(out), "", tokens); err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if text, ok := strings.CutPrefix(line, "VIBEQ_SUMMARY="); ok && strings.TrimSpace(text) != "" {
			return fmt.Sprintf("%.600s", strings.TrimSpace(text)), nil
		}
	}
	return "The assistant prepared a fix. Compare the edits with both original versions.", nil
}
