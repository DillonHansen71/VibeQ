package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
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
	cfg = childlessConfig(task, cfg)
	if err := applySinglePlan(st, &task, &cfg); err != nil {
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
	moved, err := integrateUpstream(st, repo, task, cfg)
	if err != nil {
		return err
	}
	tip, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	att, err := st.OpenMergeAttempt(task.ID)
	if err != nil {
		return err
	}
	if att != nil {
		if moved && tip != att.ExpectedCommit {
			if err := st.MarkRebuild(att.ID, task.TargetBranch); err != nil {
				return err
			}
			return errRebuild
		}
		return mergeOpen(ctx, st, repo, task, cfg, *att, tip)
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return block(st, task.ID, "merge", "merge", summary, evidence)
	}
	if task.CandidateCommit == "" {
		return fmt.Errorf("task %s has no candidate commit", task.ID)
	}
	landing, err := gitx.PrepareLanding(repo, task.BaseCommit, task.CandidateCommit, tip, paths.Worktree(repo, "merge-"+task.ID))
	if errors.Is(err, gitx.ErrConflict) {
		instructions, lookupErr := conflictRework(st, &cfg, task, "", task.CandidateCommit, tip, task.Profile)
		if lookupErr != nil {
			return lookupErr
		}
		if instructions != "" || cfg.ConflictPolicy == "rework" && (!cfg.AutoMerge || task.Mode == config.VibeMax) {
			repairInput := task
			if instructions != "" {
				repairInput.Prompt += "\nAgreed next step: " + instructions
			}
			landing, err = reworkConflict(ctx, st, repo, repairInput, cfg, tip)
			if err != nil {
				return err
			}
			if instructions != "" {
				if checkErr := gitx.CheckConflictResolution(repo, tip, landing); checkErr != nil {
					return block(st, task.ID, "merge", "merge", "merge conflict", checkErr.Error())
				}
			}
		} else {
			return block(st, task.ID, "merge", "merge", "merge conflict", err.Error())
		}
	} else if err != nil {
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
	return casAndFinish(st, repo, task, id, landing, tip3, task.ID, func() error {
		return st.FinalizeDelivery(id, task.ID, landing)
	})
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
	return casAndFinish(st, repo, task, att.ID, att.LandingCommit, att.ExpectedCommit, task.ID, func() error {
		return st.FinalizeDelivery(att.ID, task.ID, att.LandingCommit)
	})
}

func runMergeChecks(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, landing string) error {
	if task.Mode == config.VibeMax {
		return st.SkipPhases(task.ID, "", landing, "merge_acceptance")
	}
	wt := paths.Worktree(repo, "merge-"+task.ID)
	if landing == task.CandidateCommit {
		wt = paths.Worktree(repo, "work-"+task.ID)
	}
	return runUntil(ctx, func() error {
		return runAcceptance(ctx, st, repo, task, cfg, wt, landing, "merge_acceptance")
	})
}

func casAndFinish(st *store.Store, repo string, task store.Parent, attemptID, landing, expected, workID string, finish func() error) error {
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
	switch FaultToken(repo) {
	case FaultBeforeRefUpdate:
		log.Printf("fault injection before ref update for %s", task.ID)
		return ErrFaultInjected
	case FaultMoveTipBeforeCAS:
		// One shot: a second pass in this same merge must see the new tip and land on it.
		if err := os.Remove(paths.Fault(repo)); err != nil {
			return err
		}
		if err := gitx.NudgeBranch(repo, task.TargetBranch, "external tip move"); err != nil {
			return err
		}
	}
	blockCheckout := func() error {
		if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
			if workID != task.ID {
				return blockSub(st, store.Subtask{ID: workID, ParentID: task.ID}, "merge", "merge", summary, evidence)
			}
			return block(st, task.ID, "merge", "merge", summary, evidence)
		}
		return nil
	}
	if err := blockCheckout(); err != nil {
		return err
	}
	if err := gitx.LandBranch(repo, task.TargetBranch, landing, expected); err != nil {
		if errors.Is(err, gitx.ErrTipMoved) {
			if err := st.MarkRebuild(attemptID, task.TargetBranch); err != nil {
				return err
			}
			return errRebuild
		}
		if blocked := blockCheckout(); blocked != nil {
			return blocked
		}
		return err
	}
	if faultArmed(repo) {
		log.Printf("fault injection after ref update for %s", task.ID)
		return ErrFaultInjected
	}
	if err := finish(); err != nil {
		return err
	}
	publishDelivery(st, repo, task, landing)
	_ = gitx.RemoveWorktree(repo, paths.Worktree(repo, "work-"+workID))
	_ = gitx.RemoveWorktree(repo, paths.Worktree(repo, "merge-"+workID))
	log.Printf("landed %s on %s at %s", task.ID, task.TargetBranch, short(landing))
	return nil
}

// reworkConflict replays the candidate onto expected and runs the rework command
// in the conflicted merge worktree. The returned commit's first parent is expected.
func reworkConflict(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, expected string) (string, error) {
	if len(cfg.Commands.Rework) == 0 {
		return "", block(st, task.ID, "rework", "rework", "rework command is not configured", "")
	}
	wt := paths.Worktree(repo, "merge-"+task.ID)
	if err := gitx.EnsureDetached(repo, wt, expected); err != nil {
		return "", err
	}
	if err := gitx.CherryPickCandidate(wt, task.BaseCommit, task.CandidateCommit); err != nil {
		// Leave the conflict in place for the rework command.
		err = runUntil(ctx, func() error {
			return runParentRework(ctx, st, repo, task, cfg, wt)
		})
		if err != nil {
			_ = gitx.CherryPickAbort(wt)
			return "", err
		}
	}
	return gitx.Head(wt)
}

func runParentRework(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, worktree string) error {
	phaseID, err := st.BeginPhase(task.ID, "rework", "")
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, worktree, cfg.Commands.Rework, phaseEnv(envFor(task, task.CandidateCommit), cfg, "rework"), tasklog.Open(repo, task.ID, "Repair"), cfg.Team.Worker(task.Profile, true), false)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		evidence := trim(out + "\n" + err.Error())
		_ = st.FinishPhase(phaseID, "failed", "", evidence, "", tokens)
		n, nerr := st.FailedCount(task.ID, "rework")
		if nerr != nil {
			return nerr
		}
		if n > retryLimit(st, task.ID) {
			return block(st, task.ID, "rework", "rework", "rework exhausted", evidence)
		}
		log.Printf("task %s rework failed (%d), retrying", task.ID, n)
		return errRetry
	}
	dirty, err := gitx.Dirty(worktree)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
		return err
	}
	if dirty {
		if err := gitx.CommitAll(worktree, commitMessage("rework "+task.Prompt)); err != nil {
			_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
			return err
		}
	}
	head, err := gitx.Head(worktree)
	if err != nil {
		return err
	}
	return st.FinishPhase(phaseID, "passed", head, "reworked "+head+"\n"+trim(out), "", tokens)
}

func checkoutBlock(repo, branch string) (string, string, bool) {
	cos, err := gitx.BranchCheckouts(repo, branch)
	if err != nil {
		return "could not inspect worktrees", err.Error(), true
	}
	if len(cos) == 0 || (len(cos) == 1 && !cos[0].Dirty) {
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

// Recheck pending checkout requests, including requests saved by older workers.
func resumeCheckoutMerges(st *store.Store, repo string) error {
	inputs, err := st.ListOpenInputs()
	if err != nil {
		return err
	}
	for _, in := range inputs {
		if !in.IsCheckoutBlock() {
			continue
		}
		task, err := st.GetParent(in.ParentID)
		if err != nil {
			return err
		}
		if _, _, blocked := checkoutBlock(repo, task.TargetBranch); !blocked {
			if err := st.ResumeCheckout(in); err != nil {
				return err
			}
		}
	}
	return nil
}

func conflictRework(st *store.Store, cfg *config.Config, task store.Parent, child, candidate, tip, profile string) (string, error) {
	instructions, err := st.AgreedConflict(task.ID, child, candidate, tip)
	if instructions != "" && len(cfg.Commands.Rework) == 0 {
		cfg.Commands.Rework = findProfile(*cfg, profile).Work
		if len(cfg.Commands.Rework) == 0 {
			cfg.Commands.Rework = cfg.Commands.Work
		}
	}
	return instructions, err
}
