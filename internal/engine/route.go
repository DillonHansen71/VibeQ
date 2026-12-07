package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/store"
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
	if len(cfg.Commands.Route) == 0 {
		return st.MarkRouted(task.ID, cfg.Profile.Name)
	}
	out, _, err := execCmd(ctx, repo, cfg.Commands.Route, envFor(task, task.BaseCommit))
	if err != nil {
		return fmt.Errorf("route: %v\n%s", err, trim(out))
	}
	var plan routePlan
	if err := json.Unmarshal([]byte(jsonObject(out)), &plan); err != nil {
		return fmt.Errorf("route json: %w\n%s", err, trim(out))
	}
	if len(plan.Deliverables) <= 1 {
		name := cfg.Profile.Name
		if len(plan.Deliverables) == 1 && plan.Deliverables[0].Profile != "" {
			name = plan.Deliverables[0].Profile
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
