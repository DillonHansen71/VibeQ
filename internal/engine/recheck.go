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
)

// ReviewDelta fetches a single known PR ref and compares it to the last
// approved revision. Previewing a diff must never check out remote files,
// run an assistant or perform the checks that the user is considering.
func ReviewDelta(ctx context.Context, repo, task string, link store.ReviewLink) (store.Change, error) {
	st, err := store.Open(repo)
	if err != nil {
		return store.Change{}, err
	}
	defer st.Close()
	snap, err := st.TaskSnapshot(task)
	if err != nil {
		return store.Change{}, err
	}
	t := snap.Tasks[0]
	p, ok := t.Publication(link.ManagedID)
	ref, err := github.ParseLink(link.URL)
	if !ok || err != nil || !strings.EqualFold(ref.Project, t.Project) || !p.CanRecheck(t.TargetBranch, link) {
		return store.Change{}, store.ErrPublicationChanged
	}
	head := link.GitHub.HeadCommit
	if err := gitx.FetchReviewHead(ctx, repo, ref, p.WorkID, head); err != nil {
		return store.Change{}, err
	}
	return store.Change{ChildID: p.Child(), Label: fmt.Sprintf("Outside edits · GitHub #%d", ref.Number), Base: p.PublishedCommit, Commit: head}, nil
}

func recheckPR(ctx context.Context, st *store.Store, repo string, task store.Parent, p store.Publication) error {
	ref, err := github.ParseLink(p.URL)
	if err != nil || !task.Hosted() || !strings.EqualFold(ref.Project, task.Project) {
		return errors.New("the pull request destination changed")
	}
	pr, err := (github.Client{Dir: repo}).Read(ctx, ref)
	if err != nil {
		return err
	}
	if pr.Fork || pr.State == "closed" || pr.Head != p.Branch() || pr.Base != task.TargetBranch || pr.HeadCommit != p.Revision {
		return errors.New("the pull request changed again. Refresh it and check the latest edits")
	}
	if err := gitx.FetchReviewHead(ctx, repo, ref, p.WorkID, p.Revision); err != nil {
		return err
	}
	if ok, err := gitx.IsAncestor(repo, p.BaseCommit, p.Revision); err != nil || !ok {
		return errors.New("this branch no longer includes the original base. Check its history on GitHub")
	}
	if err := gitx.CheckConflictResolution(repo, p.BaseCommit, p.Revision); err != nil {
		return errors.New("the outside edits could contain unresolved conflicts. Check them on GitHub")
	}
	if same, err := gitx.SameTree(repo, p.BaseCommit, p.Revision); err != nil || same {
		return errors.New("the outside edits removed the proposed change. Check the pull request on GitHub")
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	task.Plan, err = st.ApprovedPlan(task.ID)
	if err != nil {
		return err
	}
	wt := paths.Worktree(repo, "recheck-"+p.WorkID)
	defer gitx.RemoveWorktree(repo, wt)
	var argv, env []string
	if p.Child() != "" {
		sub, err := st.GetSubtask(p.Child())
		if err != nil {
			return err
		}
		env = subEnv(task, sub, p.Revision)
		argv = childAcceptance(task, cfg, sub)
	} else {
		cfg = childlessConfig(task, cfg)
		if err := applySinglePlan(st, &task, &cfg); err != nil {
			return err
		}
		env = envFor(task, p.Revision)
		argv = cfg.Commands.Acceptance
	}
	if task.Mode == config.VibeMax {
		if err := st.SkipPhases(task.ID, p.Child(), p.Revision, "pr_review"); err != nil {
			return err
		}
	} else {
		if err := gitx.EnsureDetached(repo, wt, p.Revision); err != nil {
			return err
		}
		if err := reviewExact(ctx, st, repo, cfg, task, p.Child(), wt, p.Revision, "pr_review", "Review outside edits", env); err != nil {
			return errors.New("the review of outside edits failed. See task activity for details")
		}
	}
	if err := recordedCheck(ctx, st, repo, task, p.Child(), wt, p.Revision, "pr_check", argv, phaseEnv(env, cfg, "validation")); err != nil {
		return err
	}
	// Keep the selected commit reachable even if a subsequent preview
	// replaces the temporary pull request ref.
	if err := gitx.PinReview(repo, p.WorkID, p.Revision); err != nil {
		return err
	}
	return st.Rechecked(p)
}
