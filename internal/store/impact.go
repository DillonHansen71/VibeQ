package store

import (
	"fmt"
	"slices"
	"strings"
)

// dependencyImpact counts only direct waits that still matter. A step
// waiting for both API and design cannot start just because API merged.
type dependencyImpact struct {
	waiting  map[string][]string
	waitedBy map[string][]string
	releases map[string][]string
}

func (t Task) dependencyImpact() dependencyImpact {
	impact := dependencyImpact{map[string][]string{}, map[string][]string{}, map[string][]string{}}
	if len(t.Subtasks) == 0 {
		return impact
	}
	keys := map[string]string{}
	ids := map[string][]string{}
	var repairs []string
	for _, sub := range t.Subtasks {
		if sub.Status == "complete" {
			continue
		}
		keys[sub.ID] = sub.Key
		if sub.Corrective {
			repairs = append(repairs, sub.ID)
		}
	}
	wait := func(id, after string) {
		if keys[id] == "" || keys[after] == "" || id == after || slices.Contains(ids[id], after) {
			return
		}
		ids[id] = append(ids[id], after)
		impact.waiting[id] = append(impact.waiting[id], keys[after])
		impact.waitedBy[after] = append(impact.waitedBy[after], keys[id])
	}
	for _, dep := range t.Dependencies {
		wait(dep.SubtaskID, dep.DependsOn)
	}
	for _, sub := range t.Subtasks {
		if sub.Held {
			for _, repair := range repairs {
				wait(sub.ID, repair)
			}
		}
	}
	for _, sub := range t.Subtasks {
		if after := ids[sub.ID]; len(after) == 1 && !sub.NeedsInput && (sub.Status == "queued" || sub.Held) {
			impact.releases[after[0]] = append(impact.releases[after[0]], sub.Key)
		}
		slices.Sort(impact.waiting[sub.ID])
		slices.Sort(impact.waitedBy[sub.ID])
	}
	for _, keys := range impact.releases {
		slices.Sort(keys)
	}
	return impact
}

func (d Decision) Impact() string {
	if n := len(d.Unblocks); n > 0 {
		return fmt.Sprintf("After merge · %d can continue · %s", n, strings.Join(d.Unblocks, ", "))
	}
	if len(d.Dependents) > 0 {
		return "Also waiting · " + strings.Join(d.Dependents, ", ")
	}
	return ""
}

// Consequence is determined by the workflow, never by model output.
func (d Decision) Consequence() string {
	switch d.Action {
	case "approve_plan":
		return "Approval starts the planned work."
	case "revise_plan":
		return "Approval asks for a revised plan."
	case "plan_repair":
		return "Approval asks the assistant to plan another repair."
	case "apply_repair":
		return "Approval applies the repair and runs the checks again."
	case "resolve_conflict":
		return "Approval lets the assistant resolve the conflict and merge the result."
	case "apply_fix":
		return "Approval merges this version if the project still matches."
	case "retry":
		return "Approval retries the paused step with the agreed guidance."
	case "merge":
		return "Approval queues this change for " + d.Branch + "."
	case "publish":
		return "Approval sends this version to GitHub for review."
	case "merge_github":
		return "Confirming requests a merge on GitHub after local checks."
	}
	return ""
}

// taskImpact considers only queued requests. Saved ideas never imply
// permission to start work even after their prerequisites have merged.
func (snap Snapshot) taskImpact() dependencyImpact {
	impact := dependencyImpact{map[string][]string{}, map[string][]string{}, map[string][]string{}}
	for _, t := range snap.Tasks {
		if t.Status != "queued" || len(t.Prerequisites) == 0 {
			continue
		}
		title, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		impact.waiting[t.ID] = t.WaitingOn()
		for _, p := range t.Prerequisites {
			if p.Status == "complete" {
				continue
			}
			impact.waitedBy[p.ID] = append(impact.waitedBy[p.ID], title)
			if len(impact.waiting[t.ID]) == 1 && !t.NeedsInput {
				impact.releases[p.ID] = append(impact.releases[p.ID], title)
			}
		}
	}
	return impact
}

// Attribute cross-request impact to the entire task or its last required
// part. Earlier parts alone cannot unlock the next request.
func (t Task) combinedImpact(project dependencyImpact) dependencyImpact {
	impact := t.dependencyImpact()
	impact.waiting[""] = project.waiting[t.ID]
	var last string
	if len(t.Subtasks) > 0 {
		for _, s := range t.Subtasks {
			if s.Required && s.Status != "complete" {
				if last != "" {
					return impact
				}
				last = s.ID
			}
		}
	}
	impact.waitedBy[last] = append(impact.waitedBy[last], project.waitedBy[t.ID]...)
	impact.releases[last] = append(impact.releases[last], project.releases[t.ID]...)
	return impact
}
