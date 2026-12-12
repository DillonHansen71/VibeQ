package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

type routePlan struct {
	Deliverables []routeDeliverable `json:"deliverables"`
	ParentCheck  string             `json:"parent_check"`
}

type routeDeliverable struct {
	Key       string   `json:"key"`
	Profile   string   `json:"profile"`
	Prompt    string   `json:"prompt"`
	Check     string   `json:"check"`
	DependsOn []string `json:"depends_on"`
}

// routeTask persists the routing result before any subtask harness starts.
// One deliverable stays a childless parent. Several deliverables become subtasks.
func routeTask(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) error {
	if cfg.Assignment == "auto" {
		plan, err := assignWork(ctx, st, repo, task, cfg)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return block(st, task.ID, "planning", "routing", assistantProblem(err, "Could not assign the work"), err.Error())
		}
		return saveRoute(st, task, cfg, plan)
	}
	if cfg.Assignment != "" {
		return st.MarkRouted(task.ID, cfg.Assignment)
	}
	if cfg.UseDesignRole(task.Prompt) {
		return st.MarkRouted(task.ID, "frontend")
	}
	if len(cfg.Commands.Route) == 0 {
		return st.MarkRouted(task.ID, cfg.Profile.Name)
	}
	env := envFor(task, task.BaseCommit)
	if task.Mode != config.VibeMax {
		context, err := st.RecentTaskSummaries(task.ID, task.TargetBranch)
		if err != nil {
			return err
		}
		env = append(env, "VIBEQ_TASK_CONTEXT="+context)
	}
	out, tokens, err := execCmd(ctx, repo, cfg.Commands.Route, env, tasklog.Open(repo, task.ID, "Routing"))
	if tokens != nil {
		recordUsage(st, task.ID, map[string]int64{store.UnknownModel: int64(*tokens)})
	}
	if err != nil {
		return fmt.Errorf("route: %v\n%s", err, trim(out))
	}
	var plan routePlan
	if err := json.Unmarshal([]byte(jsonObject(out)), &plan); err != nil {
		return fmt.Errorf("route json: %w\n%s", err, trim(out))
	}
	if err := validateDependencies(plan.Deliverables); err != nil {
		return err
	}
	return saveRoute(st, task, cfg, plan)
}

func saveRoute(st *store.Store, task store.Parent, cfg config.Config, plan routePlan) error {
	if len(plan.Deliverables) <= 1 {
		name := cfg.Profile.Name
		if len(plan.Deliverables) == 1 && plan.Deliverables[0].Profile != "" {
			name = plan.Deliverables[0].Profile
		}
		if task.Mode != config.VibeMax && len(plan.Deliverables) == 1 {
			d := plan.Deliverables[0]
			return st.SaveRouting(task.ID, name, plan.ParentCheck, nil, store.Criterion{Kind: "deliverable", Text: d.Prompt}, store.Criterion{Kind: "deliverable_check", Text: d.Check})
		}
		return st.MarkRouted(task.ID, name)
	}
	subs := make([]store.Subtask, 0, len(plan.Deliverables))
	for _, d := range plan.Deliverables {
		if d.Key == "" || strings.TrimSpace(d.Prompt) == "" {
			return fmt.Errorf("route deliverable needs a key and a prompt")
		}
		prof := findProfile(cfg, d.Profile)
		subs = append(subs, store.Subtask{
			Key:         d.Key,
			Deliverable: d.Prompt,
			Prompt:      d.Prompt,
			Profile:     prof.Name,
			Harness:     prof.Harness,
			Model:       prof.Model,
			Effort:      prof.Effort,
			CheckText:   d.Check,
			Required:    true,
			DependsOn:   d.DependsOn,
		})
	}
	return st.SaveRouting(task.ID, cfg.Profile.Name, plan.ParentCheck, subs)
}

func findProfile(cfg config.Config, name string) config.Profile {
	if name == "" || name == cfg.Profile.Name {
		return cfg.Profile
	}
	for _, p := range cfg.Profiles {
		if p.Name == name {
			return p
		}
	}
	return config.Profile{Name: name, Harness: "command"}
}

func jsonObject(out string) string {
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end < start {
		return out
	}
	return out[start : end+1]
}

func proposePlan(ctx context.Context, repo string, st *store.Store, task store.Parent, cfg config.Config, subs []store.Subtask) error {
	var plan strings.Builder
	fmt.Fprintf(&plan, "Outcome: %s\n", task.Prompt)
	if len(subs) == 0 {
		fmt.Fprintf(&plan, "Work profile: %s\nAcceptance: %s\n", task.Profile, strings.Join(childlessConfig(task, cfg).Commands.Acceptance, " "))
	} else {
		deps, err := st.ListDependencies(task.ID)
		if err != nil {
			return err
		}
		keys := map[string]string{}
		for _, sub := range subs {
			keys[sub.ID] = sub.Key
		}
		for _, sub := range subs {
			fmt.Fprintf(&plan, "%s (%s): %s\n  Check: %s\n", sub.Key, sub.Profile, sub.Prompt, strings.Join(childAcceptance(task, cfg, sub), " "))
			for _, dep := range deps {
				if dep.SubtaskID == sub.ID {
					fmt.Fprintf(&plan, "  Depends on %s\n", keys[dep.DependsOn])
				}
			}
		}

		if task.SubmittedCheck != nil && *task.SubmittedCheck != "" {
			fmt.Fprintf(&plan, "Final check: %s\n", *task.SubmittedCheck)
		}
	}
	criteria, err := st.Criteria(task.ID)
	if err != nil {
		return err
	}
	for _, c := range criteria {
		fmt.Fprintf(&plan, "%s: %s\n", c.Kind, c.Text)
	}
	previous, err := st.PlanDiscussion(task.ID)
	if err != nil {
		return err
	}
	proposal, err := planWithHarness(ctx, st, repo, task, cfg, task.BaseCommit, plan.String()+"\n"+previous, tasklog.Open(repo, task.ID, "Planning"))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return block(st, task.ID, "planning", "planning", assistantProblem(err, "Could not generate a plan"), err.Error())
	}
	plan.WriteString("\nImplementation plan\n" + proposal)
	if task.Mode != config.Vibes {
		return st.RecordPhase(store.PhaseAttempt{ParentID: task.ID, Phase: "plan", Status: "passed", Evidence: plan.String()})
	}
	return block(st, task.ID, "plan", "plan", "Approve this plan to start work, or request changes.", plan.String())
}

// applySinglePlan binds the routed instructions and extra checks of a
// childless verified task to work, candidate verification and landing.
func applySinglePlan(st *store.Store, task *store.Parent, cfg *config.Config) error {
	if task.Mode == config.VibeMax {
		return nil
	}
	criteria, err := st.Criteria(task.ID)
	if err != nil {
		return err
	}
	for _, c := range criteria {
		switch c.Kind {
		case "deliverable":
			task.Prompt += "\nPlanned deliverable: " + c.Text
		case "deliverable_check", "parent_check":
			// Pass both commands as arguments so shell syntax in one check
			// cannot change the control flow of the other.
			cfg.Commands.Acceptance = append([]string{"sh", "-c", `check=$1; shift; "$@" && sh -c "$check"`, "vibeq-check", c.Text}, cfg.Commands.Acceptance...)
		}
	}
	return nil
}
