package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/github"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func revisePR(ctx context.Context, st *store.Store, repo string, p store.Publication) error {
	task, err := st.GetParent(p.ParentID)
	if err != nil {
		return err
	}
	if p.State == "rechecking" {
		err = recheckPR(ctx, st, repo, task, p)
	} else {
		err = prepareRevision(ctx, st, repo, task, p)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, store.ErrPublicationChanged) {
		return nil
	}
	if err != nil {
		return st.PublicationFailed(p, err)
	}
	return nil
}

func prepareRevision(ctx context.Context, st *store.Store, repo string, task store.Parent, p store.Publication) error {
	ref, err := github.ParseLink(p.URL)
	if err != nil || !task.Hosted() || !strings.EqualFold(ref.Project, task.Project) {
		return fmt.Errorf("the review destination changed")
	}
	pr, err := (github.Client{Dir: repo}).Read(ctx, ref)
	if err != nil {
		return err
	}
	if pr.Fork || pr.State != "open" || pr.Base != task.TargetBranch || pr.Head != p.Branch() || pr.HeadCommit != p.PublishedCommit {
		return errors.New("this GitHub review changed. Refresh it before requesting another edit")
	}
	tip, err := gitx.FetchReviewBase(ctx, repo, task.Project, task.TargetBranch, p.WorkID)
	if err != nil {
		return err
	}
	if ok, err := gitx.IsAncestor(repo, p.BaseCommit, tip); err != nil || !ok {
		return errors.New("the target no longer includes the original base. Check the GitHub history")
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	task.Plan, err = st.ApprovedPlan(task.ID)
	if err != nil {
		return err
	}
	profile, prompt := task.Profile, task.Prompt
	env := envFor(task, p.PublishedCommit)
	if p.Child() != "" {
		sub, err := st.GetSubtask(p.Child())
		if err != nil {
			return err
		}
		if err := checkPrerequisites(st, repo, task, sub, tip); err != nil {
			return err
		}
		profile, prompt = sub.Profile, sub.Prompt
		env = subEnv(task, sub, p.PublishedCommit)
	}
	wt := paths.Worktree(repo, "revise-"+p.WorkID)
	hasConflict, err := gitx.PrepareRevision(repo, wt, p.BaseCommit, p.PublishedCommit, tip)
	if err != nil {
		return err
	}
	defer gitx.RemoveWorktree(repo, wt)
	if hasConflict {
		prompt += "\nThis checkout contains conflicting changes from the latest base. Preserve both intentions and remove all conflict markers."
		if p.Child() != "" {
			snap, err := st.TaskSnapshot(task.ID)
			if err != nil {
				return err
			}
			t := snap.Tasks[0]
			for _, part := range t.Subtasks {
				if prior, ok := t.Publication(part.ID); ok && prior.State == "merged" {
					prompt += fmt.Sprintf("\nAlready merged for this request (context only): %q", part.Prompt)
				}
			}
		}
		prompt += "\nExplain which changes you kept from each side. If they cannot be reconciled, leave the conflict unresolved."
	}
	// The only review feedback supplied to a harness is the text chosen by
	// the person requesting this revision. Never copy a whole comment feed.
	prompt += "\nRevise this pull request in the private checkout. Do not publish or change remote branches.\nRequested revision:\n" + p.Revision
	env = append(env, "VIBEQ_BASE="+tip, "VIBEQ_PROMPT="+prompt, "VIBEQ_REVIEW_URL="+p.URL)
	argv := repairCommand(cfg, profile)
	var phase string
	if p.Child() == "" {
		phase, err = st.BeginPhase(task.ID, "pr_revision", "")
	} else {
		phase, err = st.BeginPhaseSub(task.ID, p.Child(), "pr_revision", "")
	}
	if err != nil {
		return err
	}
	out, tokens, err := execAssistant(ctx, st, task.ID, wt, argv, phaseEnv(env, cfg, "rework"), tasklog.Open(repo, task.ID, "Revise pull request"), cfg.Team.Worker(profile, true), "revision")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	failure := func(reason error) error {
		if saveErr := st.FinishPhase(phase, "failed", "", trim(reason.Error()+"\n"+out), "", tokens); saveErr != nil {
			return saveErr
		}
		return fmt.Errorf("the assistant could not revise the pull request. See task activity for details")
	}
	if err != nil {
		return failure(err)
	}
	dirty, err := gitx.Dirty(wt)
	if err != nil {
		return failure(err)
	}
	if dirty {
		if err := gitx.CommitAll(wt, "Review changes"); err != nil {
			return failure(err)
		}
	}
	head, err := gitx.Head(wt)
	if err != nil {
		return failure(err)
	}
	if err := gitx.CheckConflictResolution(repo, tip, head); err != nil {
		return failure(err)
	}
	for _, other := range []string{tip, p.PublishedCommit} {
		same, err := gitx.SameTree(repo, head, other)
		if err != nil {
			return failure(err)
		}
		if same {
			return failure(errors.New("the assistant produced no revised change"))
		}
	}
	commit, err := gitx.PublicCandidate(repo, tip, head, p.PublishedCommit, p.Title)
	if err != nil {
		return failure(err)
	}
	if hasConflict && p.Child() != "" {
		if err := checkHostedResult(ctx, st, repo, task, p, commit, "pr_conflict_check"); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return failure(err)
		}
	}
	// Pin the candidate before removing the private editing checkout.
	if err := gitx.EnsureDetached(repo, paths.Worktree(repo, "work-"+p.WorkID), commit); err != nil {
		return failure(err)
	}
	return st.CommitRevision(p, tip, commit, phase, trim(out), tokens)
}

func repairCommand(cfg config.Config, profile string) []string {
	if len(cfg.Commands.Rework) > 0 {
		return cfg.Commands.Rework
	}
	if argv := findProfile(cfg, profile).Work; len(argv) > 0 {
		return argv
	}
	return cfg.Commands.Work
}
