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
	"vibeq/internal/tasklog"
)

func advanceSubtasks(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) error {
	sub, ok, err := st.NextRunnableSubtask(task.ID)
	if err != nil {
		return err
	}
	if !ok {
		return errIdle
	}
	return advanceOneSubtask(ctx, st, repo, task, cfg, sub)
}

func childAcceptance(task store.Parent, cfg config.Config, sub store.Subtask) []string {
	if strings.TrimSpace(sub.CheckText) != "" {
		return []string{"sh", "-c", sub.CheckText}
	}
	if len(cfg.Commands.Acceptance) == 0 && task.SubmittedCheck != nil && *task.SubmittedCheck != "" {
		// Older configurations can omit the project command when submitting an override.
		return []string{"sh", "-c", *task.SubmittedCheck}
	}
	return cfg.Commands.Acceptance
}

func advanceOneSubtask(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask) error {
	guidance, err := st.RetryGuidance(task.ID, sub.ID)
	if err != nil {
		return err
	}
	task.Plan += guidance
	if sub.Status == "queued" {
		if err := st.SetSubtaskStatus(sub.ID, "running"); err != nil {
			return err
		}
		sub.Status = "running"
	}
	if sub.BaseCommit == "" {
		var tip string
		if task.Hosted() {
			tip, err = gitx.FetchReviewBase(ctx, repo, task.Project, task.TargetBranch, sub.ID)
			if err == nil {
				err = checkPrerequisites(st, repo, task, sub, tip)
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return blockSub(st, sub, "github", "github", "Could not read the GitHub target", err.Error())
			}
		} else {
			tip, err = gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
		}
		if err == nil {
			err = checkTaskDependencies(st, repo, task.ID, tip)
		}
		if err != nil {
			return err
		}
		if err := st.SetSubtaskBase(sub.ID, tip); err != nil {
			return err
		}
		sub.BaseCommit = tip
	}
	workCfg := cfg
	prof := findProfile(cfg, sub.Profile)
	if len(prof.Work) > 0 {
		workCfg.Commands.Work = prof.Work
	}
	workCfg.Commands.Acceptance = childAcceptance(task, cfg, sub)
	if len(workCfg.Commands.Rework) == 0 {
		workCfg.Commands.Rework = workCfg.Commands.Work
	}
	if sub.Status == "rework" {
		if err := runUntil(ctx, func() error { return runSubtaskRework(ctx, st, repo, task, workCfg, sub) }); err != nil {
			return err
		}
		var err error
		sub, err = st.GetSubtask(sub.ID)
		if err != nil {
			return err
		}
	}
	if sub.CandidateCommit == "" {
		if err := runUntil(ctx, func() error { return runSubtaskWork(ctx, st, repo, task, workCfg, sub) }); err != nil {
			return err
		}
		var err error
		sub, err = st.GetSubtask(sub.ID)
		if err != nil {
			return err
		}
	}
	var publication store.Publication
	if task.Hosted() {
		publication, err = preparePublication(st, repo, task, sub.ID, sub.BaseCommit, sub.CandidateCommit)
		if err != nil {
			return blockSub(st, sub, "github", "github", "Could not prepare the pull request", err.Error())
		}
		sub.CandidateCommit = publication.Candidate
		if publication.Revision != "" {
			sub.Prompt += "\nRequested revision:\n" + publication.Revision
		}
	}
	if task.Mode == config.VibeMax {
		if err := st.SkipPhases(task.ID, sub.ID, sub.CandidateCommit, "model_review", "acceptance"); err != nil {
			return err
		}
		if task.Hosted() {
			return offerPublication(st, repo, publication)
		}
		return st.ReadyToMerge(task.ID, sub.ID, true)
	}
	reviewed, ok, err := st.PassedCommitSub(sub.ID, "model_review")
	if err != nil {
		return err
	}
	if !ok || reviewed != sub.CandidateCommit {
		if err := runSubtaskReview(ctx, st, repo, task, workCfg, sub); err != nil {
			return err
		}
	}
	accepted, ok, err := st.PassedCommitSub(sub.ID, "acceptance")
	if err != nil {
		return err
	}
	if !ok || accepted != sub.CandidateCommit {
		if err := runSubtaskAcceptance(ctx, st, repo, task, workCfg, sub, paths.Worktree(repo, "work-"+sub.ID), sub.CandidateCommit, "acceptance"); err != nil {
			return err
		}
	}
	if task.Hosted() {
		return offerPublication(st, repo, publication)
	}
	return st.ReadyToMerge(task.ID, sub.ID, cfg.AutoMerge)
}

func advanceSubtaskMerge(ctx context.Context, st *store.Store, repo string, task store.Parent, sub store.Subtask) error {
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
		err := mergeSubtaskOnce(ctx, st, repo, task, cfg, sub)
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
	return blockSub(st, sub, "merge", "merge", "target branch kept moving", "")
}

func mergeSubtaskOnce(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask) error {
	tip, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return err
	}
	att, err := st.OpenSubtaskMerge(sub.ID)
	if err != nil {
		return err
	}
	if att != nil {
		return mergeSubtaskOpen(ctx, st, repo, task, cfg, sub, *att, tip)
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return blockSub(st, sub, "merge", "merge", summary, evidence)
	}
	if sub.CandidateCommit == "" {
		return fmt.Errorf("subtask %s has no candidate commit", sub.ID)
	}
	landing, err := prepareLocalLanding(ctx, st, repo, task, cfg, &sub, tip)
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
		return blockSub(st, sub, "merge", "merge", summary, evidence)
	}
	if err := runSubtaskMergeChecks(ctx, st, repo, task, cfg, sub, landing); err != nil {
		return err
	}
	remaining, err := st.RemainingRequired(task.ID)
	if err != nil {
		return err
	}
	if remaining <= 1 {
		if err := runParentChecks(ctx, st, repo, task, cfg, sub, landing); err != nil {
			return err
		}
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
		SubtaskID:      sub.ID,
		Branch:         task.TargetBranch,
		ExpectedCommit: tip3,
		LandingCommit:  landing,
		Status:         "open",
	}); err != nil {
		return err
	}
	return casAndFinish(st, repo, task, id, landing, tip3, sub.ID, func() error {
		return st.FinalizeSubtask(id, sub.ID, task.ID, landing)
	})
}

func mergeSubtaskOpen(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, att store.MergeAttempt, tip string) error {
	anc, err := gitx.IsAncestor(repo, att.LandingCommit, tip)
	if err != nil {
		return err
	}
	if anc {
		return st.FinalizeSubtask(att.ID, sub.ID, task.ID, att.LandingCommit)
	}
	if tip != att.ExpectedCommit {
		if err := st.MarkAmbiguous(att.ID, att.Branch); err != nil {
			return err
		}
		return blockSub(st, sub, "merge", "merge", "target branch moved and delivery is ambiguous",
			fmt.Sprintf("expected %s\nlanding %s\ntip %s", att.ExpectedCommit, att.LandingCommit, tip))
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return blockSub(st, sub, "merge", "merge", summary, evidence)
	}
	if err := runSubtaskMergeChecks(ctx, st, repo, task, cfg, sub, att.LandingCommit); err != nil {
		return err
	}
	remaining, err := st.RemainingRequired(task.ID)
	if err != nil {
		return err
	}
	if remaining <= 1 {
		if err := runParentChecks(ctx, st, repo, task, cfg, sub, att.LandingCommit); err != nil {
			return err
		}
	}
	return casAndFinish(st, repo, task, att.ID, att.LandingCommit, att.ExpectedCommit, sub.ID, func() error {
		return st.FinalizeSubtask(att.ID, sub.ID, task.ID, att.LandingCommit)
	})
}

func runSubtaskWork(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask) error {
	wt := paths.Worktree(repo, "work-"+sub.ID)
	if err := gitx.EnsureDetached(repo, wt, sub.BaseCommit); err != nil {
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
	if head != sub.BaseCommit && !dirty {
		return passSubtaskWork(st, task.ID, sub.ID, head, "adopted existing commit "+head, nil, "")
	}
	phaseID, err := st.BeginPhaseSub(task.ID, sub.ID, "work", "")
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Work, phaseEnv(workEnv(subEnv(task, sub, head), sub.Prompt, task.Plan), cfg, "work"), tasklog.Open(repo, task.ID, sub.Key+" · Work"), cfg.Team.Worker(sub.Profile, false), "work")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		evidence := trim(out + "\n" + err.Error())
		_ = st.FinishPhase(phaseID, "failed", "", evidence, "", tokens)
		return retryOrBlockSub(st, sub, "work", assistantProblem(err, "work command failed"), evidence)
	}
	dirty, err = gitx.Dirty(wt)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
		return err
	}
	if dirty {
		if err := gitx.CommitAll(wt, commitMessage(sub.Prompt)); err != nil {
			_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
			return err
		}
	}
	head, err = gitx.Head(wt)
	if err != nil {
		return err
	}
	if head == sub.BaseCommit {
		_ = st.FinishPhase(phaseID, "failed", head, "harness made no changes", "", tokens)
		return retryOrBlockSub(st, sub, "work", "harness made no changes", trim(out))
	}
	return passSubtaskWork(st, task.ID, sub.ID, head, "committed "+head+"\n"+trim(out), tokens, phaseID)
}

func passSubtaskWork(st *store.Store, parentID, subID, commit, evidence string, tokens *int, phaseID string) error {
	if phaseID == "" {
		id, err := st.BeginPhaseSub(parentID, subID, "work", "")
		if err != nil {
			return err
		}
		phaseID = id
	}
	if err := st.FinishPhase(phaseID, "passed", commit, evidence, "", tokens); err != nil {
		return err
	}
	return st.SetSubtaskCandidate(subID, commit)
}

func runSubtaskReview(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask) error {
	wt := paths.Worktree(repo, "work-"+sub.ID)
	if err := gitx.EnsureDetached(repo, wt, sub.CandidateCommit); err != nil {
		return err
	}
	hash := store.Hash("model-review\n" + sub.Prompt)
	phaseID, err := st.BeginPhaseSub(task.ID, sub.ID, "model_review", hash)
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Review, phaseEnv(subEnv(task, sub, sub.CandidateCommit), cfg, "validation"), tasklog.Open(repo, task.ID, sub.Key+" · Review"), cfg.Team.For("review"), "review")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		evidence := trim(out + "\n" + err.Error())
		_ = st.FinishPhase(phaseID, "failed", sub.CandidateCommit, evidence, hash, tokens)
		if summary := assistantProblem(err, ""); summary != "" {
			return blockSub(st, sub, "model_review", "model_review", summary, evidence)
		}
		return validationFailed(st, task, sub.ID, "model_review", "model review failed", evidence)
	}
	if err := gitx.VerifyCheckout(wt, sub.CandidateCommit, false); err != nil {
		evidence := trim(err.Error() + "\n" + out)
		_ = st.FinishPhase(phaseID, "failed", sub.CandidateCommit, evidence, hash, tokens)
		return validationFailed(st, task, sub.ID, "model_review", "model review changed the worktree", evidence)
	}
	return st.FinishPhase(phaseID, "passed", sub.CandidateCommit, "reviewed "+sub.CandidateCommit+"\n"+trim(out), hash, tokens)
}

func runSubtaskAcceptance(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, worktree, commit, phase string) error {
	if err := gitx.EnsureDetached(repo, worktree, commit); err != nil {
		return err
	}
	accText := strings.Join(cfg.Commands.Acceptance, " ")
	hash := store.Hash(accText)
	if phase == "merge_acceptance" {
		ok, err := st.HasPassingEvidenceSub(sub.ID, "merge_acceptance", commit, hash)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		ok, err = st.HasPassingEvidenceSub(sub.ID, "acceptance", commit, hash)
		if err != nil {
			return err
		}
		if ok {
			return st.RecordPhaseSub(sub.ID, store.PhaseAttempt{
				ParentID: task.ID, Phase: "merge_acceptance", Status: "passed",
				CriteriaHash: hash, CommitID: commit,
				Evidence: "reused acceptance evidence for " + commit,
			})
		}
	}
	phaseID, err := st.BeginPhaseSub(task.ID, sub.ID, phase, hash)
	if err != nil {
		return err
	}
	out, tokens, err := execCmd(ctx, worktree, cfg.Commands.Acceptance, phaseEnv(subEnv(task, sub, commit), cfg, "validation"), tasklog.Open(repo, task.ID, sub.Key+" · "+phase))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		err = gitx.VerifyCheckout(worktree, commit, true)
	}
	if err != nil {
		evidence := trim(fmt.Sprintf("candidate %s\n%s\n%s", commit, out, err.Error()))
		_ = st.FinishPhase(phaseID, "failed", commit, evidence, hash, tokens)
		return validationFailed(st, task, sub.ID, phase, "acceptance check failed", evidence)
	}
	return st.FinishPhase(phaseID, "passed", commit, "passed "+commit+"\n"+trim(out), hash, tokens)
}

func runSubtaskMergeChecks(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, landing string) error {
	if task.Mode == config.VibeMax {
		return st.SkipPhases(task.ID, sub.ID, landing, "merge_acceptance")
	}
	workCfg := cfg
	workCfg.Commands.Acceptance = childAcceptance(task, cfg, sub)
	wt := paths.Worktree(repo, "merge-"+sub.ID)
	if landing == sub.CandidateCommit {
		wt = paths.Worktree(repo, "work-"+sub.ID)
	}
	return runUntil(ctx, func() error {
		return runSubtaskAcceptance(ctx, st, repo, task, workCfg, sub, wt, landing, "merge_acceptance")
	})
}

func runSubtaskRework(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask) error {
	wt := paths.Worktree(repo, "work-"+sub.ID)
	base := sub.CandidateCommit
	if base == "" {
		base = sub.BaseCommit
	}
	if err := gitx.EnsureDetached(repo, wt, base); err != nil {
		return err
	}
	phaseID, err := st.BeginPhaseSub(task.ID, sub.ID, "rework", "")
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, cfg.Commands.Rework, phaseEnv(subEnv(task, sub, base), cfg, "rework"), tasklog.Open(repo, task.ID, sub.Key+" · Repair"), cfg.Team.Worker(sub.Profile, true), "repair")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		evidence := trim(out + "\n" + err.Error())
		_ = st.FinishPhase(phaseID, "failed", "", evidence, "", tokens)
		return retryOrBlockSub(st, sub, "rework", assistantProblem(err, "rework command failed"), evidence)
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return err
	}
	if dirty {
		if err := gitx.CommitAll(wt, commitMessage("rework "+sub.Prompt)); err != nil {
			_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
			return err
		}
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return err
	}
	if err := st.FinishPhase(phaseID, "passed", head, "reworked "+head+"\n"+trim(out), "", tokens); err != nil {
		return err
	}
	if err := st.SetSubtaskCandidate(sub.ID, head); err != nil {
		return err
	}
	return st.SetSubtaskStatus(sub.ID, "running")
}

func runParentChecks(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, landing string) error {
	check, ok, err := st.ParentCheck(task.ID)
	if err != nil {
		return err
	}
	if ok {
		if err := runParentCriterion(ctx, st, repo, task, sub, landing, "parent_check", check.Text, phaseEnv(subEnv(task, sub, landing), cfg, "validation")); err != nil {
			return err
		}
	}
	// Older snapshots stored --check only as the effective shell command.
	// Its origin is ambiguous, so retain that check on the combined landing.
	var submitted string
	if task.SubmittedCheck != nil {
		submitted = *task.SubmittedCheck
	} else if cmd := cfg.Commands.Acceptance; len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" {
		submitted = cmd[2]
	}
	if submitted == "" {
		return nil
	}
	return runParentCriterion(ctx, st, repo, task, sub, landing, "submitted_check", submitted, phaseEnv(envFor(task, landing), cfg, "validation"))
}

func runParentCriterion(ctx context.Context, st *store.Store, repo string, task store.Parent, sub store.Subtask, landing, phase, command string, env []string) error {
	if task.Mode == config.VibeMax {
		return st.SkipPhases(task.ID, "", landing, phase)
	}
	hash := store.Hash(command)
	passed, err := st.HasPassingEvidence(task.ID, phase, landing, hash)
	if err != nil {
		return err
	}
	if passed {
		return nil
	}
	wt := paths.Worktree(repo, "merge-"+sub.ID)
	if landing == sub.CandidateCommit {
		wt = paths.Worktree(repo, "work-"+sub.ID)
	}
	if err := gitx.EnsureDetached(repo, wt, landing); err != nil {
		return err
	}
	phaseID, err := st.BeginPhase(task.ID, phase, hash)
	if err != nil {
		return err
	}
	out, tokens, err := execCmd(ctx, wt, []string{"sh", "-c", command}, env, tasklog.Open(repo, task.ID, sub.Key+" · "+phase))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		err = gitx.VerifyCheckout(wt, landing, true)
	}
	if err == nil {
		return st.FinishPhase(phaseID, "passed", landing, "passed "+landing+"\n"+trim(out), hash, tokens)
	}
	evidence := trim(fmt.Sprintf("candidate %s\n%s\n%s", landing, out, err.Error()))
	_ = st.FinishPhase(phaseID, "failed", landing, evidence, hash, tokens)
	if phase == "parent_check" && task.Mode == config.Vibes {
		return validationFailed(st, task, sub.ID, phase, "parent check failed", evidence)
	}
	if phase == "submitted_check" {
		return validationFailed(st, task, sub.ID, phase, "submitted acceptance check failed", evidence)
	}
	key := fixKeyFrom(out)
	if key == "" {
		return validationFailed(st, task, sub.ID, "parent_check", "parent check failed", evidence)
	}
	n, err := st.CountCorrective(task.ID)
	if err != nil {
		return err
	}
	// Count is taken before insert. A limit of 0 matches phase retries: the first
	// failure already exceeds the allowance, so no corrective is created.
	if n >= retryLimit(st, task.ID) {
		return validationFailed(st, task, sub.ID, "parent_check", "corrective retry limit exhausted", evidence)
	}
	if key == sub.Key {
		return validationFailed(st, task, sub.ID, phase, "parent check failed", evidence)
	}
	origin, err := st.SubtaskByKey(task.ID, key)
	if err != nil {
		return validationFailed(st, task, sub.ID, "parent_check", "parent check named an unknown subtask", evidence+"\n"+key)
	}
	if origin.Status != "complete" {
		return validationFailed(st, task, sub.ID, "parent_check", "parent check named a subtask that has not landed", evidence)
	}
	if _, exists, err := st.OpenCorrective(task.ID, key); err != nil {
		return err
	} else if !exists {
		fix := store.Subtask{
			ParentID:    task.ID,
			Key:         key + "-fix",
			Deliverable: "corrective for " + key,
			Prompt:      "corrective for " + key + "\n" + evidence,
			Profile:     origin.Profile,
			Harness:     origin.Harness,
			Model:       origin.Model,
			Effort:      origin.Effort,
			Status:      "queued",
			CheckText:   origin.CheckText,
			Corrects:    key,
			Required:    true,
			Corrective:  true,
		}
		if taken, err := st.SubtaskByKey(task.ID, fix.Key); err == nil && taken.ID != "" {
			fix.Key = key + "-fix-" + store.NewID()
		}
		if err := st.InsertSubtask(fix); err != nil {
			return err
		}
		log.Printf("corrective subtask %s for %s", fix.Key, key)
	}
	if err := st.HoldSubtask(sub.ID); err != nil {
		return err
	}
	return errBlocked
}

// reworkSubtaskConflict replays the subtask candidate onto expected and runs the
// rework command in the conflicted merge worktree. The returned commit's first
// parent is expected.
func reworkSubtaskConflict(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, expected string) (string, error) {
	if len(cfg.Commands.Rework) == 0 {
		return "", blockSub(st, sub, "rework", "rework", "rework command is not configured", "")
	}
	wt := paths.Worktree(repo, "merge-"+sub.ID)
	if err := gitx.EnsureDetached(repo, wt, expected); err != nil {
		return "", err
	}
	if err := gitx.CherryPickCandidate(wt, sub.BaseCommit, sub.CandidateCommit); err != nil {
		if !errors.Is(err, gitx.ErrConflict) {
			return "", err
		}
		err = runUntil(ctx, func() error {
			return runSubtaskConflictRework(ctx, st, repo, task, cfg, sub, wt)
		})
		if err != nil {
			_ = gitx.CherryPickAbort(wt)
			return "", err
		}
	}
	return gitx.Head(wt)
}

func runSubtaskConflictRework(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub store.Subtask, worktree string) error {
	phaseID, err := st.BeginPhaseSub(task.ID, sub.ID, "rework", "")
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, worktree, cfg.Commands.Rework, phaseEnv(subEnv(task, sub, sub.CandidateCommit), cfg, "rework"), tasklog.Open(repo, task.ID, sub.Key+" · Conflict repair"), cfg.Team.Worker(sub.Profile, true), "conflict")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		evidence := trim(out + "\n" + err.Error())
		_ = st.FinishPhase(phaseID, "failed", "", evidence, "", tokens)
		n, nerr := st.FailedCountSub(sub.ID, "rework")
		if nerr != nil {
			return nerr
		}
		if n > retryLimit(st, sub.ParentID) {
			return blockSub(st, sub, "rework", "rework", "rework exhausted", evidence)
		}
		log.Printf("subtask %s rework failed (%d), retrying", sub.ID, n)
		return errRetry
	}
	dirty, err := gitx.Dirty(worktree)
	if err != nil {
		_ = st.FinishPhase(phaseID, "failed", "", err.Error(), "", tokens)
		return err
	}
	if dirty {
		if err := gitx.CommitAll(worktree, commitMessage("rework "+sub.Prompt)); err != nil {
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

func retryOrBlockSub(st *store.Store, sub store.Subtask, phase, summary, evidence string) error {
	n, err := st.FailedCountSub(sub.ID, phase)
	if err != nil {
		return err
	}
	if n > retryLimit(st, sub.ParentID) {
		return blockSub(st, sub, phase, phase, summary, evidence)
	}
	log.Printf("subtask %s phase %s failed (%d), retrying", sub.ID, phase, n)
	return errRetry
}

func blockSub(st *store.Store, sub store.Subtask, phase, transition, summary, evidence string) error {
	if err := st.OpenSubtaskInput(sub.ID, sub.ParentID, phase, transition, summary, evidence); err != nil {
		return err
	}
	log.Printf("needs input %s %s: %s", sub.ID, phase, summary)
	return errBlocked
}

func subEnv(task store.Parent, sub store.Subtask, commit string) []string {
	return []string{
		"VIBEQ_PROMPT=" + sub.Prompt,
		"VIBEQ_PLAN=" + task.Plan,
		"VIBEQ_MODE=" + task.Mode,
		"VIBEQ_TASK_ID=" + sub.ID,
		"VIBEQ_PARENT_ID=" + task.ID,
		"VIBEQ_PARENT_PROMPT=" + task.Prompt,
		"VIBEQ_BRANCH=" + task.TargetBranch,
		"VIBEQ_BASE=" + sub.BaseCommit,
		"VIBEQ_COMMIT=" + commit,
		"VIBEQ_PROFILE=" + sub.Profile,
	}
}

func fixKeyFrom(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "VIBEQ_FIX=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "VIBEQ_FIX="))
		}
	}
	return ""
}
