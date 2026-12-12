package engine

import (
	"context"
	"fmt"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

// Review the repaired result itself. The original candidate's review cannot
// vouch for edits made while resolving a conflict in the merge checkout.
func reviewResolution(ctx context.Context, st *store.Store, repo string, cfg config.Config, task store.Parent, sub *store.Subtask, tip, landing string) error {
	child, workID := "", task.ID
	if sub != nil {
		child, workID = sub.ID, sub.ID
	}
	if landing == tip {
		return fmt.Errorf("the repair did not produce a change directly on the latest target")
	}
	if err := gitx.VerifyResolution(repo, tip, landing); err != nil {
		return err
	}
	if task.Mode == config.VibeMax {
		return st.SkipPhases(task.ID, child, landing, "conflict_review")
	}
	wt := paths.Worktree(repo, "merge-"+workID)
	if err := gitx.EnsureDetached(repo, wt, landing); err != nil {
		return err
	}
	env := envFor(task, landing)
	if sub != nil {
		env = subEnv(task, *sub, landing)
	}
	env = append(env, "VIBEQ_BASE="+tip, "VIBEQ_CONFLICT_REVIEW=1")
	return reviewExact(ctx, st, repo, cfg, task, child, wt, landing, "conflict_review", "Conflict review", env)
}

// Review an exact revision without entering the automatic repair path.
// A check cannot vouch for a different checkout or edit the submitted result.
func reviewExact(ctx context.Context, st *store.Store, repo string, cfg config.Config, task store.Parent, child, wt, landing, phase, label string, env []string) error {
	var id string
	var err error
	if child == "" {
		id, err = st.BeginPhase(task.ID, phase, "")
	} else {
		id, err = st.BeginPhaseSub(task.ID, child, phase, "")
	}
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Review, phaseEnv(env, cfg, "validation"), tasklog.Open(repo, task.ID, label), cfg.Team.For("review"), "review")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		err = gitx.VerifyCheckout(wt, landing, false)
	}
	if err != nil {
		reason := trim(label + " failed: " + err.Error() + "\n" + out)
		if saveErr := st.FinishPhase(id, "failed", landing, reason, "", tokens); saveErr != nil {
			return saveErr
		}
		return fmt.Errorf("%s", reason)
	}
	return st.FinishPhase(id, "passed", landing, "reviewed "+landing+"\n"+trim(out), "", tokens)
}
