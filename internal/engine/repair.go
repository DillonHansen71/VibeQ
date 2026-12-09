package engine

import (
	"context"
	"fmt"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/paths"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func validationFailed(st *store.Store, task store.Parent, child, phase, summary, evidence string) error {
	for _, line := range strings.Split(evidence, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "candidate ") {
			r := []rune(line)
			if len(r) > 140 {
				line = string(r[:139]) + "…"
			}
			summary += " · " + line
			break
		}
	}
	if err := st.QueueRepair(task.ID, child, phase, summary, evidence); err != nil {
		return err
	}
	return errBlocked
}

func processRepair(ctx context.Context, st *store.Store, repo string, in store.InputRequest) error {
	task, err := st.GetParent(in.ParentID)
	if err != nil {
		return err
	}
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil {
		return err
	}
	commit := task.CandidateCommit
	repairLabel := ""
	prompt := task.Prompt
	profile := task.Profile
	env := envFor(task, commit)
	if in.SubtaskID != "" {
		sub, err := st.GetSubtask(in.SubtaskID)
		if err != nil {
			return err
		}
		commit, prompt, profile = sub.CandidateCommit, sub.Prompt, sub.Profile
		env = subEnv(task, sub, commit)
		repairLabel = sub.Key + " · "
	}
	if in.Status == "planning" {
		task.Profile = profile
		original, err := st.ApprovedPlan(task.ID)
		if err != nil {
			return err
		}
		request := fmt.Sprintf("Deliverable: %s\nValidation failed during %s: %s\n%s\n%s\nPropose a short rework plan and how to verify it.", prompt, in.Phase, in.Summary, in.Evidence, in.Response)
		plan, err := planWithHarness(ctx, st, repo, task, cfg, commit, "Accepted implementation plan:\n"+original+"\n"+withInstructions(request, cfg.Prompts["rework"]), tasklog.Open(repo, task.ID, repairLabel+"Repair plan"))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return st.RepairError(in, "Repair planner failed: "+err.Error())
		}
		n, err := st.AutomaticRepairs(task.ID, in.SubtaskID)
		if err != nil {
			return err
		}
		evidence := in.Evidence
		if in.Response != "" {
			evidence += "\n" + in.Response
		}
		return st.SetRepairProposal(in, evidence+"\n\nRework plan\n"+plan, task.Mode == config.Vibing && in.Response == "" && !strings.HasPrefix(in.Summary, "corrective retry limit exhausted") && n < cfg.RetryLimit)
	}
	argv := cfg.Commands.Rework
	if len(argv) == 0 {
		argv = findProfile(cfg, profile).Work
	}
	if len(argv) == 0 {
		argv = cfg.Commands.Work
	}
	dir := paths.Worktree(repo, "repair-"+in.ID)
	if err := gitx.EnsureDetached(repo, dir, commit); err != nil {
		return st.RepairError(in, err.Error())
	}
	defer gitx.RemoveWorktree(repo, dir)
	env = append(env, "VIBEQ_TASK_PROMPT="+prompt, "VIBEQ_PLAN="+in.Evidence, "VIBEQ_PROMPT="+prompt+"\nRepair the failed validation:\n"+in.Evidence)
	out, tokens, err := execAssistant(ctx, st, task.ID, dir, argv, phaseEnv(env, cfg, "rework"), tasklog.Open(repo, task.ID, repairLabel+"Repair"), cfg.Team.Worker(profile, true), false)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return st.FailedRepair(in, "Repair command failed · "+err.Error(), trim(out+"\n"+err.Error()), tokens)
	}
	dirty, err := gitx.Dirty(dir)
	if err != nil {
		return err
	}
	if dirty {
		if err := gitx.CommitAll(dir, commitMessage("Repair "+prompt)); err != nil {
			return st.RepairError(in, err.Error())
		}
	}
	head, err := gitx.Head(dir)
	if err != nil {
		return err
	}
	return st.CommitRepair(in, head, strings.TrimSpace("Applied rework plan\n"+out), tokens)
}
