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
)

// Both a standalone task and each part of a split request use the same
// conflict policy. They differ only in whose instructions and checks apply.
func prepareLocalLanding(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config, sub *store.Subtask, tip string) (string, error) {
	if err := checkTaskDependencies(st, repo, task.ID, tip); err != nil {
		return "", err
	}
	work, child, profile, base, candidate := task.ID, "", task.Profile, task.BaseCommit, task.CandidateCommit
	if sub != nil {
		work, child, profile, base, candidate = sub.ID, sub.ID, sub.Profile, sub.BaseCommit, sub.CandidateCommit
	}
	approved, ok, err := st.ApprovedFix(task.ID, child)
	if err != nil {
		return "", err
	}
	if ok {
		c := approved.Conflict
		invalidate := func(why string) (string, error) {
			if err := st.InvalidateFix(approved, base, candidate, tip, why); err != nil {
				return "", err
			}
			return "", errBlocked
		}
		if c.Base != base || c.Candidate != candidate || c.Target != tip {
			return invalidate("The project changed after approval. Ask for a fresh proposal before merging.")
		}
		if err := gitx.VerifyResolution(repo, tip, c.Resolution); err != nil {
			return invalidate("The approved repair could not be verified. Ask for a fresh proposal.")
		}
		// The existing landing pipeline will rerun the current request's
		// checks and guard the target before the final ref update.
		if err := checkPriorChanges(ctx, st, repo, task, child, c, c.Resolution); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return invalidate("The repair no longer passes the earlier checks. Describe a change or try another fix.")
		}
		return c.Resolution, nil
	}
	landing, err := gitx.PrepareLanding(repo, base, candidate, tip, paths.Worktree(repo, "merge-"+work))
	var pick *gitx.Conflict
	if !errors.As(err, &pick) {
		return landing, err
	}
	c := store.ConflictInfo{Base: base, Candidate: candidate, Target: tip, Paths: pick.Paths}
	contextInfo := describeOverlap(st, repo, task.TargetBranch, &c)
	pause := func(propose bool, reason string) (string, error) {
		if err := st.OpenConflict(task.ID, child, c, propose, reason); err != nil {
			return "", err
		}
		return "", errBlocked
	}
	instructions, err := conflictRework(st, &cfg, task, child, candidate, tip, profile)
	if err != nil {
		return "", err
	}
	if cfg.ConflictPolicy == "propose" {
		return pause(true, pick.Error())
	}
	// Preserve existing explicit agreements and the legacy opt-in repair
	// policy. Automatic local merges still pause by default.
	if instructions == "" && !(cfg.ConflictPolicy == "rework" && (!cfg.AutoMerge || task.Mode == config.VibeMax)) {
		return pause(false, pick.Error())
	}
	if instructions != "" {
		contextInfo += "\nAgreed next step: " + instructions
	}
	if sub == nil {
		task.Prompt += contextInfo
		landing, err = reworkConflict(ctx, st, repo, task, cfg, tip)
	} else {
		part := *sub
		part.Prompt += contextInfo
		sub = &part
		landing, err = reworkSubtaskConflict(ctx, st, repo, task, cfg, part, tip)
	}
	if err != nil {
		return "", err
	}
	if err := reviewResolution(ctx, st, repo, cfg, task, sub, tip, landing); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return pause(false, err.Error())
	}
	if err := checkPriorChanges(ctx, st, repo, task, child, &c, landing); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return pause(false, err.Error())
	}
	return landing, nil
}

func describeOverlap(st *store.Store, repo, branch string, c *store.ConflictInfo) string {
	c.Previous = nil
	c.Warning = ""
	var b strings.Builder
	fmt.Fprintf(&b, "\nConflict context: the proposed change is %s..%s. The target is now %s. Preserve both changes wherever compatible.", c.Base, c.Candidate, c.Target)
	fmt.Fprintf(&b, "\nConflicting files: %q.", c.Paths[:min(20, len(c.Paths))])
	commits, limited, err := gitx.OverlapHistory(repo, c.Base, c.Target, c.Paths)
	if err != nil || len(commits) == 0 || limited {
		c.Warning = "Some earlier changes could not be matched to a project check."
	}
	for _, id := range commits {
		prev, err := st.PriorChange(branch, id)
		if err != nil || prev.Task == "" {
			c.Warning = "Some earlier edits came from outside VibeQ. Review that both changes still work."
			c.Previous = append(c.Previous, store.PriorChange{Commit: id})
			continue
		}
		c.Previous = append(c.Previous, prev)
		text := ""
		if prev.Subtask == "" {
			if t, err := st.GetParent(prev.Task); err == nil {
				text = t.Prompt
			}
		} else if part, err := st.GetSubtask(prev.Subtask); err == nil {
			text = part.Prompt
		}
		if text != "" {
			fmt.Fprintf(&b, "\nEarlier request already on the target (context only): %.1500q", text)
		}
	}
	return b.String()
}
