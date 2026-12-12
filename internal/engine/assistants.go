package engine

import (
	"cmp"
	"slices"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

// AssistantLoad describes current reservations by program, across roles.
// Only program names and task IDs go to the CLI. The TUI joins the local
// task titles it already knows for display.
type AssistantLoad struct {
	Name     string                `json:"name"`
	Parallel int                   `json:"parallel"`
	Minutes  int                   `json:"timeout_minutes"`
	Running  int                   `json:"running"`
	Waiting  int                   `json:"waiting"`
	Calls    []store.AssistantCall `json:"calls"`
}

func ProjectAssistants(cfg config.Config) []string {
	var programs []string
	add := func(name string) {
		key := config.AssistantKey(name)
		if key != "" && key != "command" && !slices.Contains(programs, key) {
			programs = append(programs, key)
		}
	}
	for _, role := range cfg.Team {
		add(role.Assistant)
	}
	if cfg.Team == nil {
		for _, cmd := range [][]string{cfg.Commands.Plan, cfg.Commands.Work, cfg.Commands.Review, cfg.Commands.Rework} {
			if len(cmd) > 0 && !config.Placeholder(cmd) {
				add(cmd[0])
			}
		}
		if len(cfg.Commands.Plan) == 0 {
			add(cfg.Phases["planning"].Harness)
			if cfg.Phases["planning"].Harness == "" || cfg.Phases["planning"].Harness == "command" {
				add(cfg.Profile.Harness)
				if (cfg.Profile.Harness == "" || cfg.Profile.Harness == "command") && len(cfg.Discovered) > 0 {
					add(cfg.Discovered[0])
				}
			}
		}
	}
	for _, profile := range cfg.Profiles {
		if len(profile.Work) > 0 {
			add(profile.Work[0])
		} else {
			add(profile.Harness)
		}
	}
	slices.Sort(programs)
	return programs
}

func AssistantLoads(names []string, limits config.AssistantLimits, calls []store.AssistantCall) []AssistantLoad {
	byName := map[string]*AssistantLoad{}
	get := func(name string) *AssistantLoad {
		if a := byName[name]; a != nil {
			return a
		}
		l := limits[name]
		a := &AssistantLoad{Name: name, Parallel: l.Parallel, Minutes: l.TimeoutMinutes(), Calls: []store.AssistantCall{}}
		byName[name] = a
		return a
	}
	for _, name := range names {
		get(name)
	}
	for name := range limits {
		get(name)
	}
	for _, call := range calls {
		a := get(call.Name)
		a.Calls = append(a.Calls, call)
		if call.Waiting() {
			a.Waiting++
		} else {
			a.Running++
		}
	}
	result := make([]AssistantLoad, 0, len(byName))
	for _, a := range byName {
		slices.SortFunc(a.Calls, func(a, b store.AssistantCall) int {
			return cmp.Or(cmp.Compare(a.QueuedAt, b.QueuedAt), cmp.Compare(a.Task, b.Task))
		})
		result = append(result, *a)
	}
	slices.SortFunc(result, func(a, b AssistantLoad) int { return cmp.Compare(a.Name, b.Name) })
	return result
}
