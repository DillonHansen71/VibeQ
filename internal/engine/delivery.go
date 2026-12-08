package engine

import (
	"encoding/json"
	"log"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

func integrateUpstream(st *store.Store, repo string, task store.Parent, cfg config.Config) (bool, error) {
	if !cfg.Remote.Upstream || strings.TrimSpace(cfg.Remote.URL) == "" || cfg.Remote.Base == "" {
		return false, nil
	}
	ref := "refs/remotes/vibeq/" + cfg.Remote.Base
	if err := gitx.FetchBranch(repo, cfg.Remote.URL, cfg.Remote.Base, ref); err != nil {
		return false, err
	}
	remote, err := gitx.RevParse(repo, ref)
	if err != nil {
		return false, err
	}
	local, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
	if err != nil {
		return false, err
	}
	if remote == local {
		return false, nil
	}
	canFF, err := gitx.IsAncestor(repo, local, remote)
	if err != nil {
		return false, err
	}
	if !canFF {
		return false, nil
	}
	if summary, evidence, blocked := checkoutBlock(repo, task.TargetBranch); blocked {
		return false, block(st, task.ID, "merge", "merge", summary, evidence)
	}
	if err := gitx.UpdateRefCAS(repo, task.TargetBranch, remote, local); err != nil {
		return false, err
	}
	log.Printf("upstream fast-forward %s to %s", task.TargetBranch, short(remote))
	return true, nil
}

func publishDelivery(st *store.Store, repo string, task store.Parent, landing string) {
	cfg, err := config.Parse(task.ConfigSnapshot)
	if err != nil || strings.TrimSpace(cfg.Remote.URL) == "" {
		return
	}
	if cfg.Remote.Push {
		if err := gitx.PushBranch(repo, cfg.Remote.URL, task.TargetBranch); err != nil {
			log.Printf("push %s: %v", task.TargetBranch, err)
			return
		}
		log.Printf("pushed %s to %s", task.TargetBranch, cfg.Remote.URL)
	}
	if !cfg.Remote.PR {
		return
	}
	parent, err := st.GetParent(task.ID)
	if err != nil || parent.Status != "complete" {
		return
	}
	base := cfg.Remote.Base
	if base == "" {
		base = task.TargetBranch
	}
	if err := st.RecordPR(store.PullRequest{
		ParentID:   task.ID,
		Remote:     cfg.Remote.URL,
		BaseBranch: base,
		HeadBranch: task.TargetBranch,
		HeadCommit: landing,
		Commits:    landing,
	}); err != nil {
		log.Printf("pr %s: %v", task.ID, err)
	}
}

func dispatchDue(st *store.Store, repo string) (bool, error) {
	due, err := st.DueSchedules(store.Now())
	if err != nil || len(due) == 0 {
		return false, err
	}
	sch := due[0]
	id, err := createParent(st, repo, sch.TargetBranch, sch.Prompt)
	if err != nil {
		return false, err
	}
	if err := st.SetScheduleActive(sch.ID, id); err != nil {
		return false, err
	}
	log.Printf("schedule %s started %s on %s", sch.ID, id, sch.TargetBranch)
	return true, nil
}

func createParent(st *store.Store, repo, branch, prompt string) (string, error) {
	if err := gitx.BranchExists(repo, branch); err != nil {
		return "", err
	}
	cfg, err := config.Load(repo)
	if err != nil {
		return "", err
	}
	base, err := gitx.RevParse(repo, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	id := store.NewID()
	err = st.InsertParent(store.Parent{
		ID:             id,
		Prompt:         prompt,
		Mode:           "vibing",
		TargetBranch:   branch,
		Status:         "queued",
		Profile:        cfg.Profile.Name,
		BaseCommit:     base,
		ConfigSnapshot: string(raw),
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
