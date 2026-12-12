package engine

import (
	"context"
	"database/sql"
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

// Make a single public commit before review. The original work attempt
// remains available for local history, including the assistant's summary.
func preparePublication(st *store.Store, repo string, task store.Parent, work, base, candidate string) (store.Publication, error) {
	p, err := st.Publication(work)
	if errors.Is(err, sql.ErrNoRows) {
		title, err := gitx.ReviewTitle(repo, base, candidate)
		if err != nil {
			return p, err
		}
		p = store.Publication{ParentID: task.ID, WorkID: work, Title: title}
	} else if err != nil {
		return p, err
	}
	p.BaseCommit = base
	p.Candidate, err = gitx.PublicCandidate(repo, base, candidate, p.PublishedCommit, p.Title)
	if err != nil {
		return p, err
	}
	if candidate != p.Candidate {
		if work == task.ID {
			err = st.SetCandidate(work, p.Candidate)
		} else {
			err = st.SetSubtaskCandidate(work, p.Candidate)
		}
	}
	return p, err
}

func offerPublication(st *store.Store, repo string, p store.Publication) error {
	if err := gitx.PinReview(repo, p.WorkID, p.Candidate); err != nil {
		return err
	}
	return st.ReadyToPublish(p)
}

func checkPrerequisites(st *store.Store, repo string, task store.Parent, sub store.Subtask, tip string) error {
	deps, err := st.ListDependencies(task.ID)
	if err != nil {
		return err
	}
	for _, d := range deps {
		if d.SubtaskID != sub.ID {
			continue
		}
		p, err := st.Publication(d.DependsOn)
		if err != nil {
			return err
		}
		if p.State != "merged" || p.MergeCommit == "" {
			return fmt.Errorf("a prerequisite has not merged on GitHub")
		}
		if ok, err := gitx.IsAncestor(repo, p.MergeCommit, tip); err != nil || !ok {
			return fmt.Errorf("the GitHub target no longer contains a prerequisite. Check the branch before retrying")
		}
	}
	return nil
}

// A GitHub problem pauses just this publication. Local work continues
// offline. Network reads for existing links never authorize code changes.
func processPublication(ctx context.Context, st *store.Store, repo string, p store.Publication) error {
	task, err := st.GetParent(p.ParentID)
	if err != nil {
		return err
	}
	if !task.Hosted() {
		return fmt.Errorf("task %s has no hosted destination", task.ID)
	}
	client := github.Client{Dir: repo}
	switch p.State {
	case "queued":
		err = publishReview(ctx, st, repo, client, task, p)
	case "verifying":
		err = verifyHostedMerge(ctx, st, repo, task, p)
	case "merging":
		err = mergeHosted(ctx, st, repo, client, task, p)
	case "watching", "changed", "closed", "merge_failed", "confirming", "revision_failed":
		link, err := st.Review(task.ID, p.URL)
		if err != nil {
			return err
		}
		ref, fetchErr := github.ParseLink(p.URL)
		var review github.Review
		if fetchErr == nil {
			review, fetchErr = client.Read(ctx, ref)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = st.SaveObservation(task.ID, link, review, fetchErr)
		if errors.Is(err, store.ErrReviewChanged) {
			return nil
		}
		return err
	default:
		return fmt.Errorf("invalid publication state %q", p.State)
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

func publishReview(ctx context.Context, st *store.Store, repo string, client github.Client, task store.Parent, p store.Publication) error {
	if err := client.CheckDestination(ctx, task.Project); err != nil {
		return err
	}
	if task.TargetBranch == p.Branch() {
		return fmt.Errorf("the proposed review branch matches the target. Choose another branch")
	}
	tip, err := gitx.FetchReviewBase(ctx, repo, task.Project, task.TargetBranch, p.WorkID)
	if err != nil {
		return err
	}
	if ok, err := gitx.IsAncestor(repo, p.BaseCommit, tip); err != nil || !ok {
		return fmt.Errorf("the GitHub target changed history. The reviewed base is no longer present")
	}
	var ref github.Reference
	sendBranch := func() error {
		return gitx.PublishReview(ctx, repo, task.Project, p.WorkID, p.BaseCommit, p.Candidate, p.PublishedCommit)
	}
	if p.URL != "" {
		ref, err = github.ParseLink(p.URL)
		if err != nil || !strings.EqualFold(ref.Project, task.Project) {
			return fmt.Errorf("the pull request destination changed")
		}
		pr, err := client.Read(ctx, ref)
		if err != nil {
			return err
		}
		if pr.State != "open" || pr.Fork || pr.Base != task.TargetBranch || pr.Head != p.Branch() ||
			pr.HeadCommit != p.PublishedCommit && pr.HeadCommit != p.Candidate {
			return fmt.Errorf("the original pull request or its head changed. Review it on GitHub")
		}
		if err := sendBranch(); err != nil {
			return err
		}
	} else {
		body := fmt.Sprintf("Proposed change for VibeQ request %s.", task.ID)
		ref, err = client.FindOrCreate(ctx, task.Project, task.TargetBranch, p.Branch(), p.Candidate, p.Title, body, sendBranch)
		if err != nil {
			return err
		}
	}
	return st.Published(p, ref)
}

func verifyHostedMerge(ctx context.Context, st *store.Store, repo string, task store.Parent, p store.Publication) error {
	if p.MergeCommit == "" {
		return errors.New("GitHub did not report a merge revision. Refresh this pull request")
	}
	tip, err := gitx.FetchReviewBase(ctx, repo, task.Project, task.TargetBranch, p.WorkID)
	if err != nil {
		return err
	}
	if ok, err := gitx.IsAncestor(repo, p.MergeCommit, tip); err != nil || !ok {
		return fmt.Errorf("the reported merge is not on the GitHub target yet. Check it and retry verification")
	}
	if err := checkHostedResult(ctx, st, repo, task, p, tip, "github_check"); err != nil {
		return err
	}
	if err = st.ConfirmHostedMerge(p); err != nil {
		return err
	}
	_ = gitx.RemoveWorktree(repo, paths.Worktree(repo, "work-"+p.WorkID))
	return nil
}

func checkHostedResult(ctx context.Context, st *store.Store, repo string, task store.Parent, p store.Publication, tip, phase string) error {
	if err := checkTaskDependencies(st, repo, task.ID, tip); err != nil {
		return err
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	wt := paths.Worktree(repo, "verify-"+p.WorkID)
	defer gitx.RemoveWorktree(repo, wt)
	var sub store.Subtask
	if p.Child() != "" {
		sub, err = st.GetSubtask(p.Child())
		if err != nil {
			return err
		}
	} else {
		cfg = childlessConfig(task, cfg)
		if err = applySinglePlan(st, &task, &cfg); err != nil {
			return err
		}
	}
	check := func(part store.Subtask) error {
		env := envFor(task, tip)
		cmd := cfg.Commands.Acceptance
		if part.ID != "" {
			env = subEnv(task, part, tip)
			cmd = childAcceptance(task, cfg, part)
		}
		return recordedCheck(ctx, st, repo, task, part.ID, wt, tip, phase, cmd, phaseEnv(env, cfg, "validation"))
	}
	if err := check(sub); err != nil {
		return err
	}
	if sub.ID != "" {
		remaining, err := st.RemainingRequired(task.ID)
		if err != nil {
			return err
		}
		// Protect previously merged parts on every combined result. Waiting
		// until the last PR could let a repair erase an earlier change.
		snap, err := st.TaskSnapshot(task.ID)
		if err != nil {
			return err
		}
		t := snap.Tasks[0]
		for _, part := range t.Subtasks {
			if part.ID == sub.ID || !part.Required {
				continue
			}
			pr, ok := t.Publication(part.ID)
			if !ok || pr.State != "merged" {
				if remaining <= 1 {
					return errors.New("still waiting for a required pull request")
				}
				continue
			}
			if present, err := gitx.IsAncestor(repo, pr.MergeCommit, tip); err != nil || !present {
				return fmt.Errorf("the GitHub target no longer contains %s", part.Key)
			}
			if err := check(part); err != nil {
				return fmt.Errorf("checking previously merged %s: %w", part.Key, err)
			}
		}
		if remaining <= 1 {
			parent, ok, err := st.ParentCheck(task.ID)
			if err != nil {
				return err
			}
			if ok {
				if err := recordedCheck(ctx, st, repo, task, "", wt, tip, "parent_check", []string{"sh", "-c", parent.Text}, phaseEnv(subEnv(task, sub, tip), cfg, "validation")); err != nil {
					return err
				}
			}
			if task.SubmittedCheck != nil && *task.SubmittedCheck != "" {
				if err := recordedCheck(ctx, st, repo, task, "", wt, tip, "submitted_check", []string{"sh", "-c", *task.SubmittedCheck}, phaseEnv(envFor(task, tip), cfg, "validation")); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// recordedCheck verifies a proposed or observed result without routing a
// failure into automatic code edits. This is important for shared history.
func recordedCheck(ctx context.Context, st *store.Store, repo string, task store.Parent, child, wt, commit, phase string, argv, env []string) error {
	if task.Mode == config.VibeMax {
		return st.SkipPhases(task.ID, child, commit, phase)
	}
	if len(argv) == 0 {
		return errors.New("this task has no check for the combined result")
	}
	if err := gitx.EnsureDetached(repo, wt, commit); err != nil {
		return err
	}
	hash := store.Hash(strings.Join(argv, "\x00"))
	var id string
	var err error
	if child == "" {
		id, err = st.BeginPhase(task.ID, phase, hash)
	} else {
		id, err = st.BeginPhaseSub(task.ID, child, phase, hash)
	}
	if err != nil {
		return err
	}
	out, tokens, err := execCmd(ctx, wt, argv, env, tasklog.Open(repo, task.ID, phase))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		err = gitx.VerifyCheckout(wt, commit, true)
	}
	if err != nil {
		if saveErr := st.FinishPhase(id, "failed", commit, trim(err.Error()+"\n"+out), hash, tokens); saveErr != nil {
			return saveErr
		}
		return fmt.Errorf("a check failed on the combined result. See task activity for details")
	}
	return st.FinishPhase(id, "passed", commit, trim(out), hash, tokens)
}

// mergeHosted runs only for an explicit, version-specific approval. Check
// GitHub once before executing local checks and again just before the write.
// GitHub also checks the expected head SHA when processing the merge.
func mergeHosted(ctx context.Context, st *store.Store, repo string, client github.Client, task store.Parent, p store.Publication) error {
	ref, err := github.ParseLink(p.URL)
	if err != nil || !strings.EqualFold(ref.Project, task.Project) || p.PublishedCommit != p.Candidate || !github.ValidMergeMethod(p.MergeMethod) {
		return errors.New("the approved pull request changed. Review it again")
	}
	read := func() (bool, error) {
		r, err := client.Read(ctx, ref)
		if err != nil {
			return false, err
		}
		if r.Fork || r.Head != p.Branch() || r.Base != task.TargetBranch || r.HeadCommit != p.PublishedCommit {
			return false, errors.New("the pull request changed. Review the latest edits before merging")
		}
		if r.State == "merged" {
			return true, nil // Already applied or recovering from a lost response.
		}
		if r.BaseCommit != p.MergeBase {
			return false, errors.New("the target moved. Refresh the review and check the new target before merging")
		}
		if msg := r.MergeBarrier(); msg != "" {
			return false, errors.New(msg)
		}
		return false, nil
	}
	if done, err := read(); err != nil {
		return err
	} else if done {
		return st.AwaitHostedMerge(p)
	}
	if err := client.CheckDestination(ctx, task.Project); err != nil {
		return err
	}
	tip, err := gitx.FetchReviewBase(ctx, repo, task.Project, task.TargetBranch, p.WorkID)
	if err != nil {
		return err
	}
	if tip != p.MergeBase {
		return errors.New("the target moved. Refresh the review before merging")
	}
	if ok, err := gitx.IsAncestor(repo, p.BaseCommit, tip); err != nil || !ok {
		return errors.New("the GitHub target no longer includes the original base")
	}
	preview, err := gitx.PreviewHostedMerge(ctx, repo, tip, p.PublishedCommit)
	if err != nil {
		return err
	}
	if err := checkHostedResult(ctx, st, repo, task, p, preview, "github_preflight"); err != nil {
		return err
	}
	if done, err := read(); err != nil {
		return err
	} else if done {
		return st.AwaitHostedMerge(p)
	}
	if err := client.Merge(ctx, ref, p.PublishedCommit, p.MergeMethod); err != nil {
		return err
	}
	return st.AwaitHostedMerge(p)
}
