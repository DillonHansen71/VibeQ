package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func assignWork(ctx context.Context, st *store.Store, repo string, task store.Parent, cfg config.Config) (routePlan, error) {
	profiles := map[string]string{}
	for _, p := range append([]config.Profile{cfg.Profile}, cfg.Profiles...) {
		description := p.Description
		if description == "" {
			switch p.Name {
			case "frontend":
				description = "Design, user interfaces and frontend work"
			case cfg.Profile.Name:
				description = "General work and unmatched tasks"
			default:
				description = p.Name
			}
		}
		profiles[p.Name] = description
	}
	input, _ := json.Marshal(struct {
		Request  string
		Default  string
		Profiles map[string]string
	}{task.Prompt, cfg.Profile.Name, profiles})
	const prompt = `Inspect the project without editing it. Choose the best configured work profile for this request. Prefer one deliverable. Split only into independently reviewable changes when the work genuinely calls for it. Use depends_on when a change must land before another starts. Use the default profile when unsure.
Return only a JSON object like {"deliverables":[{"key":"settings","profile":"general","prompt":"Save and reload email preferences.","depends_on":[]}]}. Use the exact profile names below. Provide 1 to 12 deliverables, each with a short unique alphanumeric key (hyphens and underscores allowed), a complete plain-language instruction and a list of prerequisite keys. Do not generate commands or check fields. The project provides all checks.
Request and profiles:
`
	raw, err := planningTurn(ctx, st, repo, task, cfg, task.BaseCommit, prompt+string(input), tasklog.Open(repo, task.ID, "Assigning work"), "assignment")
	if err != nil {
		return routePlan{}, err
	}
	return parseAssignment(raw, cfg)
}

var assignmentKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

// A custom router is a trusted project command. A model's response is
// untrusted and must never supply an acceptance command or a new executable.
func parseAssignment(raw string, cfg config.Config) (routePlan, error) {
	var plan routePlan
	decoder := json.NewDecoder(strings.NewReader(jsonObject(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return routePlan{}, fmt.Errorf("read assignments: %w", err)
	}
	if plan.ParentCheck != "" || len(plan.Deliverables) < 1 || len(plan.Deliverables) > 12 {
		return routePlan{}, fmt.Errorf("expected 1 to 12 assignments without commands")
	}
	for _, d := range plan.Deliverables {
		if !cfg.HasProfile(d.Profile) || !assignmentKey.MatchString(d.Key) || d.Check != "" || strings.TrimSpace(d.Prompt) == "" || len(d.Prompt) > 16000 || strings.ContainsRune(d.Prompt, 0) {
			return routePlan{}, fmt.Errorf("each assignment needs a unique short name, a configured work profile and plain instructions without check commands")
		}
	}
	if err := validateDependencies(plan.Deliverables); err != nil {
		return routePlan{}, err
	}
	return plan, nil
}

// Reject impossible plans before persisting any children. Otherwise a
// dependency loop leaves the task running forever without any runnable work.
func validateDependencies(parts []routeDeliverable) error {
	deps := map[string][]string{}
	for _, part := range parts {
		if _, exists := deps[part.Key]; exists {
			return fmt.Errorf("duplicate assignment %q", part.Key)
		}
		deps[part.Key] = part.DependsOn
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(key string) error {
		if done[key] {
			return nil
		}
		if visiting[key] {
			return fmt.Errorf("circular dependency at %q", key)
		}
		prerequisites, ok := deps[key]
		if !ok {
			return fmt.Errorf("unknown dependency %q", key)
		}
		visiting[key] = true
		seen := map[string]bool{}
		for _, dep := range prerequisites {
			if seen[dep] {
				return fmt.Errorf("duplicate dependency %q", dep)
			}
			seen[dep] = true
			if err := visit(dep); err != nil {
				return err
			}
		}
		done[key] = true
		return nil
	}
	for _, part := range parts {
		if err := visit(part.Key); err != nil {
			return err
		}
	}
	return nil
}
