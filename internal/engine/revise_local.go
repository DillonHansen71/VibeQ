package engine

import (
	"context"
	"errors"
	"fmt"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

// A revision is an edit to the exact change under review. The worker
// must preserve the previous candidate and never authorize delivery.
func reviseLocal(ctx context.Context, st *store.Store, repo string, in store.InputRequest) error {
	next, evidence, tokens, err := draftLocal(ctx, st, repo, in)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		next = ""
		evidence = trim(evidence + "\n" + err.Error())
	}
	return st.FinishLocalRevision(in, next, evidence, tokens)
}

func draftLocal(ctx context.Context, st *store.Store, repo string, in store.InputRequest) (string, string, *int, error) {
	task, err := st.GetParent(in.ParentID)
	if err != nil {
		return "", "", nil, err
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return "", "", nil, err
	}
	task.Plan, err = st.ApprovedPlan(task.ID)
	if err != nil {
		return "", "", nil, err
	}
	var sub store.Subtask
	if in.SubtaskID != "" {
		sub, err = st.GetSubtask(in.SubtaskID)
		if err != nil || sub.ParentID != task.ID {
			return "", "", nil, store.ErrDiscussionChanged
		}
	} else {
		cfg = childlessConfig(task, cfg)
		if err := applySinglePlan(st, &task, &cfg); err != nil {
			return "", "", nil, err
		}
	}
	id, base, old, prompt, profile, check := task.ID, task.BaseCommit, task.CandidateCommit, task.Prompt, task.Profile, cfg.Commands.Acceptance
	if sub.ID != "" {
		id, base, old, prompt, profile, check = sub.ID, sub.BaseCommit, sub.CandidateCommit, sub.Prompt, sub.Profile, childAcceptance(task, cfg, sub)
	}
	if task.Hosted() || task.Mode == config.VibeMax || old == "" || old != in.LastTurn().Candidate {
		return "", "", nil, store.ErrDiscussionChanged
	}
	env := func(commit string) []string {
		values := envFor(task, commit)
		if sub.ID != "" {
			values = subEnv(task, sub, commit)
		}
		request := prompt
		if task.Plan != "" {
			request += "\n\nApproved plan\n" + task.Plan
		}
		request += "\n\nRequested revision before merge\n" + in.Evidence
		return append(values, "VIBEQ_TASK_PROMPT="+prompt, "VIBEQ_REVISION="+in.Evidence, "VIBEQ_PROMPT="+request)
	}
	wt := paths.Worktree(repo, "revise-"+in.ID)
	if err := gitx.EnsureDetached(repo, wt, old); err != nil {
		return "", "", nil, err
	}
	defer gitx.RemoveWorktree(repo, wt)
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, repairCommand(cfg, profile), phaseEnv(env(old), cfg, "rework"),
		tasklog.Open(repo, task.ID, "Revise local change"), cfg.Team.Worker(profile, true), "revision")
	fail := func(err error) (string, string, *int, error) { return "", trim(out), tokens, err }
	if err != nil {
		return fail(fmt.Errorf("revision command failed: %w", err))
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return fail(err)
	}
	if dirty {
		if err := gitx.CommitAll(wt, commitMessage(prompt)); err != nil {
			return fail(err)
		}
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return fail(err)
	}
	if err := gitx.VerifyCheckout(wt, head, false); err != nil {
		return fail(err)
	}
	if ok, err := gitx.IsAncestor(repo, old, head); err != nil || !ok {
		return fail(errors.New("the edit did not build on the selected revision"))
	}
	for _, earlier := range []string{base, old} {
		if same, err := gitx.SameTree(repo, earlier, head); err != nil || same {
			return fail(errors.New("no revised change was produced"))
		}
	}
	if err := gitx.CheckConflictResolution(repo, base, head); err != nil {
		return fail(err)
	}
	// Preserve the full base-to-revision change, including the original edits.
	next, err := gitx.PrepareLanding(repo, base, head, base, wt)
	if err != nil {
		return fail(err)
	}
	if err := gitx.EnsureDetached(repo, wt, next); err != nil {
		return fail(err)
	}
	if err := reviewExact(ctx, st, repo, cfg, task, sub.ID, wt, next, "model_review", "Review requested changes", env(next)); err != nil {
		return fail(err)
	}
	if err := recordedCheck(ctx, st, repo, task, sub.ID, wt, next, "acceptance", check, phaseEnv(env(next), cfg, "validation")); err != nil {
		return fail(err)
	}
	for _, commit := range []string{old, next} {
		if err := gitx.PinReview(repo, id, commit); err != nil {
			return fail(err)
		}
	}
	return next, trim(out), tokens, nil
}
