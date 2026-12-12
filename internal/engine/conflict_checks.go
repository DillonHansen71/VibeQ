package engine

import (
	"context"
	"fmt"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
)

// Check the earlier requests whose files conflicted. Use their original
// commands and task settings, while recording results against this repair.
// Never take a command from the assistant's response or a commit message.
func checkPriorChanges(ctx context.Context, st *store.Store, repo string, current store.Parent, child string, c *store.ConflictInfo, commit string) error {
	if current.Mode == config.VibeMax {
		c.Warning = "Vibe Maxing skipped review and project checks. Inspect both changes before approving."
		return st.SkipPhases(current.ID, child, commit, "conflict_previous")
	}
	if len(c.Previous) == 0 {
		return nil
	}
	wt := paths.Worktree(repo, "prior-"+current.ID)
	defer gitx.RemoveWorktree(repo, wt)
	for i := range c.Previous {
		prior := &c.Previous[i]
		prior.Checked = false
		if prior.Task == "" {
			continue
		}
		other, err := st.GetParent(prior.Task)
		if err != nil {
			return err
		}
		if other.TargetBranch != current.TargetBranch || other.Hosted() {
			return fmt.Errorf("could not verify the earlier task's branch")
		}
		if other.Mode == config.VibeMax {
			c.Warning = "An earlier request skipped checks. Inspect that change before approving."
			continue
		}
		cfg, err := config.Parse(other.ConfigSnapshot)
		if err != nil {
			return err
		}
		other.Plan, err = st.ApprovedPlan(other.ID)
		if err != nil {
			return err
		}
		var env, argv []string
		if prior.Subtask != "" {
			part, err := st.GetSubtask(prior.Subtask)
			if err != nil {
				return err
			}
			if part.ParentID != other.ID || part.LandingCommit != prior.Commit {
				return fmt.Errorf("the earlier change no longer matches the recorded delivery")
			}
			env = subEnv(other, part, commit)
			argv = childAcceptance(other, cfg, part)
		} else {
			if other.LandingCommit != prior.Commit {
				return fmt.Errorf("the earlier request no longer matches the recorded delivery")
			}
			cfg = childlessConfig(other, cfg)
			if err := applySinglePlan(st, &other, &cfg); err != nil {
				return err
			}
			env = envFor(other, commit)
			argv = cfg.Commands.Acceptance
		}
		if len(argv) == 0 {
			c.Warning = "An earlier request had no saved check. Inspect that change before approving."
			continue
		}
		run := func(command, checkEnv []string) error {
			checkEnv = append(checkEnv, "VIBEQ_CONFLICT_PREVIOUS=1")
			if err := recordedCheck(ctx, st, repo, current, child, wt, commit, "conflict_previous", command, phaseEnv(checkEnv, cfg, "validation")); err != nil {
				return fmt.Errorf("the check for earlier request %s failed: %w", prior.Task, err)
			}
			return nil
		}
		if err := run(argv, env); err != nil {
			return err
		}
		// A completed split request also made a promise about its combined
		// result. Don't assume its individual step's check covers that.
		if prior.Subtask != "" && other.Status == "complete" {
			criterion, ok, err := st.ParentCheck(other.ID)
			if err != nil {
				return err
			}
			if ok {
				if err := run([]string{"sh", "-c", criterion.Text}, env); err != nil {
					return err
				}
			}
			if other.SubmittedCheck != nil && *other.SubmittedCheck != "" {
				if err := run([]string{"sh", "-c", *other.SubmittedCheck}, envFor(other, commit)); err != nil {
					return err
				}
			}
		}
		prior.Checked = true
	}
	return nil
}
