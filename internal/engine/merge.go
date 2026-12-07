package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

var errRebuild = errors.New("rebuild landing commit")

// advanceMerge holds the branch queue from preparation through the compare-and-swap
// ref update, including acceptance checks. The landing commit's first parent is the
// expected tip. A fault file aborts after the ref update and before delivery is recorded.
func advanceMerge(ctx context.Context, st *store.Store, repo string, task store.Parent) error {
	if err := st.AcquireQueue(task.TargetBranch, task.ID); err != nil {
		if errors.Is(err, store.ErrQueueBusy) {
			return errQueueBusy
		}
		return err
	}
	release := true
	defer func() {
		if release {
			_ = st.ReleaseQueue(task.TargetBranch, task.ID)
		}
	}()
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	for n := 0; n < 6; n++ {
		err := mergeOnce(ctx, st, repo, task, cfg)
		if errors.Is(err, errRebuild) {
			if err := st.AcquireQueue(task.TargetBranch, task.ID); err != nil {
				return err
			}
			continue
		}
		if errors.Is(err, ErrFaultInjected) {
			release = false
			return err
		}
		return err
	}
	return block(st, task.ID, "merge", "merge", "target branch kept moving", "")
}

func mergeOnce(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) error {
	tip, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	att, err := st.OpenMergeAttempt(task.ID)
	if err != nil {
		return err
	}
	if att != nil {
		return mergeOpen(ctx, st, repo, task, cfg, *att, tip)
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return block(st, task.ID, "merge", "merge", summary, evidence)
	}
	if task.CandidateCommit == "" {
		return fmt.Errorf("task %s has no candidate commit", task.ID)
	}
	landing, err := gitx.PrepareLanding(repo, task.CandidateCommit, tip, paths.Worktree(repo, "merge-"+task.ID))
	if errors.Is(err, gitx.ErrConflict) {
		summary := "merge conflict"
		if cfg.ConflictPolicy != "" && cfg.ConflictPolicy != "needs_input" {
			summary = fmt.Sprintf("merge conflict; %s is not available in this iteration", cfg.ConflictPolicy)
		}
		return block(st, task.ID, "merge", "merge", summary, err.Error())
	}
	if err != nil {
		return err
	}
	tip2, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	if tip2 != tip {
		return errRebuild
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return block(st, task.ID, "merge", "merge", summary, evidence)
	}
	if err := runMergeChecks(ctx, st, repo, task, cfg, landing); err != nil {
		return err
	}
	tip3, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	if tip3 != tip2 {
		return errRebuild
	}
	id := store.NewID()
	if err := st.CreateMergeAttempt(store.MergeAttempt{
		ID:             id,
		ParentID:       task.ID,
		Branch:         task.TargetBranch,
		ExpectedCommit: tip3,
		LandingCommit:  landing,
		Status:         "open",
	}); err != nil {
		return err
	}
	return casAndFinish(st, repo, task, id, landing, tip3)
}

func mergeOpen(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, att store.MergeAttempt, tip string) error {
	anc, err := gitx.IsAncestor(repo, att.LandingCommit, tip)
	if err != nil {
		return err
	}
	if anc {
		return st.FinalizeDelivery(att.ID, task.ID, att.LandingCommit)
	}
	if tip != att.ExpectedCommit {
		if err := st.MarkAmbiguous(att.ID, att.Branch); err != nil {
			return err
		}
		return block(st, task.ID, "merge", "merge", "target branch moved and delivery is ambiguous",
			fmt.Sprintf("expected %s\nlanding %s\ntip %s", att.ExpectedCommit, att.LandingCommit, tip))
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return block(st, task.ID, "merge", "merge", summary, evidence)
	}
	if err := runMergeChecks(ctx, st, repo, task, cfg, att.LandingCommit); err != nil {
		return err
	}
	return casAndFinish(st, repo, task, att.ID, att.LandingCommit, att.ExpectedCommit)
}

func runMergeChecks(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, landing string) error {
	wt := paths.Worktree(repo, "merge-"+task.ID)
	if landing == task.CandidateCommit {
		wt = paths.Worktree(repo, "work-"+task.ID)
	}
	return runUntil(ctx, func() error {
		return runAcceptance(ctx, st, repo, task, cfg, wt, landing, "merge_acceptance")
	})
}

func casAndFinish(st *store.Store, repo string, task store.Parent, attemptID, landing, expected string) error {
	tip, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	if tip != expected {
		if err := st.MarkRebuild(attemptID, task.TargetBranch); err != nil {
			return err
		}
		return errRebuild
	}
	// The attempt row is already committed. The ref update is the next step.
	// Fault injection exits in the window before the delivery transaction.
	if err := gitx.UpdateRefCAS(repo, task.TargetBranch, landing, expected); err != nil {
		if errors.Is(err, gitx.ErrTipMoved) {
			if err := st.MarkRebuild(attemptID, task.TargetBranch); err != nil {
				return err
			}
			return errRebuild
		}
		return err
	}
	if faultArmed(repo) {
		log.Printf("fault injection after ref update for %s", task.ID)
		return ErrFaultInjected
	}
	if err := st.FinalizeDelivery(attemptID, task.ID, landing); err != nil {
		return err
	}
	_ = gitx.RemoveWorktree(repo, paths.Worktree(repo, "work-"+task.ID))
	_ = gitx.RemoveWorktree(repo, paths.Worktree(repo, "merge-"+task.ID))
	log.Printf("landed %s on %s at %s", task.ID, task.TargetBranch, short(landing))
	return nil
}

func checkoutBlock(repo, branch string) (string, string, bool) {
	cos, err := gitx.BranchCheckouts(repo, branch)
	if err != nil {
		return "could not inspect worktrees", err.Error(), true
	}
	if len(cos) == 0 {
		return "", "", false
	}
	locs := make([]string, 0, len(cos))
	var evidence strings.Builder
	for _, c := range cos {
		locs = append(locs, c.Path)
		if strings.TrimSpace(c.Porcelain) == "" {
			fmt.Fprintf(&evidence, "%s\nclean checkout\n", c.Path)
			continue
		}
		fmt.Fprintf(&evidence, "%s\n%s\n", c.Path, c.Porcelain)
	}
	summary := fmt.Sprintf("target branch %s is checked out at %s", branch, strings.Join(locs, ", "))
	return summary, evidence.String(), true
}
