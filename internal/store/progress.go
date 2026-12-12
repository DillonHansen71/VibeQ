package store

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"vibeq/internal/config"
)

// Stage projects the worker state onto the project board. Questions are
// independent of stage. A paused merge is still a review.
func (t Task) Stage() string {
	switch t.Status {
	case "backlog", "paused":
		return "Backlog"
	case "cancelled":
		return "Cancelled"
	case "queued":
		return "Ready"
	case "complete", "published":
		return "Done"
	case "merge_pending", "review":
		return "Review"
	}
	// A routed parent stays running while its children await delivery.
	review := false
	for _, sub := range t.Subtasks {
		if sub.Status == "running" {
			return "Working"
		}
		if sub.Status == "merge_pending" || sub.Status == "review" {
			review = true
		}
	}
	if review {
		return "Review"
	}
	return "Working"
}

func assistantName(harness, profile string) string {
	if harness == "" || harness == "command" {
		harness = profile
	}
	if harness == "" || harness == "default" || harness == "general" {
		harness = "General"
	}
	return filepath.Base(harness)
}

// Assignee returns only display names, never an executable path, prompt
// template, or other private configuration from the saved settings.
func (t Task) Assignee() string {
	return strings.Join(t.Assignees(), " + ")
}

// Assignees returns each assistant once even if it handles multiple parts.
func (t Task) Assignees() []string {
	var names []string
	add := func(harness, profile string) {
		name := assistantName(harness, profile)
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(t.Subtasks) == 0 {
		cfg, _ := config.Parse(t.ConfigSnapshot)
		if !t.Routed && cfg.Assignment == "auto" {
			return []string{"Auto assign"}
		}
		profile := t.Profile
		if !t.Routed && cfg.UseDesignRole(t.Prompt) {
			profile = "frontend"
		}
		harness := cfg.Profile.Harness
		for _, p := range cfg.Profiles {
			if p.Name == profile {
				harness = p.Harness
				break
			}
		}
		add(harness, profile)
	}
	for _, sub := range t.Subtasks {
		add(sub.Harness, sub.Profile)
	}
	return names
}

func (t Task) Progress() string {
	if t.Call != nil && t.Call.Waiting() && (!t.NeedsInput || t.WaitingForAssistant) {
		return "Waiting for " + t.Call.Name
	}
	if t.WaitingForAssistant {
		for _, sub := range t.Subtasks {
			if sub.AwaitingMerge() {
				return "Approve merge"
			}
		}
		return "Waiting for assistant"
	}
	if t.NeedsInput {
		return "Needs input"
	}
	if t.Revising {
		return "Revising"
	}
	if t.Status == "failed" {
		return "Failed"
	}
	if t.Status == "paused" {
		return "Paused"
	}
	if t.Status == "cancelled" {
		return "Cancelled"
	}
	if t.Status == "backlog" {
		return "Saved for later"
	}
	if t.Status == "queued" {
		if waiting := t.WaitingOn(); len(waiting) > 0 {
			if len(waiting) == 1 {
				return "Waiting for " + waiting[0]
			}
			return fmt.Sprintf("Waiting for %d requests", len(waiting))
		}
		return "Queued"
	}
	if t.Hosted() && (len(t.Publications) > 0 || t.Status == "complete") {
		return t.HostedProgress()
	}
	if t.Status == "complete" {
		return "Merged locally"
	}
	if t.AwaitingMerge() {
		return "Approve merge"
	}
	if t.Status == "merge_pending" {
		return "Merge requested"
	}
	if len(t.Subtasks) > 0 {
		done, ready := 0, 0
		for _, sub := range t.Subtasks {
			if sub.Status == "complete" {
				done++
			}
			if sub.AwaitingMerge() {
				ready++
			}
		}
		if ready > 0 {
			return fmt.Sprintf("%d to approve", ready)
		}
		return fmt.Sprintf("%d/%d merged", done, len(t.Subtasks))
	}
	if n := len(t.Phases); n > 0 {
		p := t.Phases[n-1]
		if p.Status == "running" {
			switch p.Phase {
			case "model_review":
				return "Reviewing"
			case "acceptance", "merge_acceptance":
				return "Checking"
			case "rework":
				return "Repairing"
			case "plan", "planning":
				return "Planning"
			}
		}
	}
	return "Working"
}

// CheckResult reports recorded evidence. It never infers test coverage from
// a successful work command or a completed merge.
type CheckResult struct {
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Reused  bool   `json:"reused,omitempty"`
	Subtask string `json:"subtask,omitempty"`
	Phase   string `json:"phase"`
	Status  string `json:"status"`
	Commit  string `json:"commit,omitempty"`
}

func (t Task) Checks() []CheckResult {
	var checks []CheckResult
	var reviewPlaceholder bool
	if t.ConfigSnapshot != "" {
		if cfg, err := config.Parse(t.ConfigSnapshot); err == nil {
			reviewPlaceholder = config.Placeholder(cfg.Commands.Review)
		}
	}
	add := func(key string, phases []PhaseAttempt, candidate, landing string, combined bool) {
		latest := map[string]PhaseAttempt{}
		onCandidate := map[string]PhaseAttempt{}
		for _, p := range phases {
			if p.Phase == "conflict_fix" {
				// A new proposal invalidates the previous proposal's checks.
				for name := range latest {
					if strings.HasPrefix(name, "conflict_") {
						delete(latest, name)
					}
				}
			}
			latest[p.Phase] = p
			if candidate != "" && p.CommitID == candidate {
				onCandidate[p.Phase] = p
			}
		}
		output := func(phase, commit string, required bool) {
			p, ok := latest[phase]
			// When a draft is set aside, recover the checks recorded
			// for the restored version instead of reporting missing ones.
			if commit == candidate && p.CommitID != commit && p.Status != "running" {
				if prior, matched := onCandidate[phase]; matched {
					p = prior
				}
			}
			if !ok && !required {
				return
			}
			status := p.Status
			if !ok || (commit != "" && p.CommitID != commit && p.Status != "running" && p.Status != "failed") {
				status = "missing"
				p.CommitID = ""
			}
			c := CheckResult{Subtask: key, Phase: phase, Status: status, Commit: p.CommitID}
			c.describe(p, reviewPlaceholder)
			checks = append(checks, c)
		}
		if !combined {
			if _, checked := onCandidate["pr_review"]; checked {
				output("pr_review", candidate, true)
				output("pr_check", candidate, true)
			} else {
				output("model_review", candidate, candidate != "")
				output("acceptance", candidate, candidate != "")
			}
			for _, phase := range []string{"conflict_review", "conflict_check", "conflict_parent", "conflict_submitted", "conflict_previous"} {
				output(phase, landing, false)
			}
			output("merge_acceptance", landing, landing != "")
			output("pr_conflict_check", "", false)
			output("github_preflight", "", false)
			output("github_check", "", false)
		} else {
			output("parent_check", landing, false)
			output("submitted_check", landing, false)
		}
	}
	for _, sub := range t.Subtasks {
		add(sub.Key, sub.Phases, sub.CandidateCommit, sub.LandingCommit, false)
	}
	add("", t.Phases, t.CandidateCommit, t.LandingCommit, len(t.Subtasks) > 0)
	return checks
}

// CheckSummary fits beside the outcome in task details.
func (t Task) CheckSummary() string {
	checks := t.Checks()
	if len(checks) == 0 {
		return ""
	}
	counts := map[string]int{}
	for _, c := range checks {
		counts[c.Result()]++
	}
	var parts []string
	for _, s := range []string{"failed", "skipped", "missing", "interrupted", "running", "placeholder", "passed"} {
		if n := counts[s]; n > 0 {
			if s == "placeholder" && n > 1 {
				s += "s"
			}
			parts = append(parts, fmt.Sprintf("%d %s", n, s))
		}
	}
	return "Checks · " + strings.Join(parts, " · ")
}

// Change identifies the exact pair of revisions to compare. For a delivered
// change, exclude unrelated edits that landed while work was in progress.
type Change struct {
	ChildID, Label, Base, Commit string
	Phases                       []PhaseAttempt
}

func (snap Snapshot) Changes(task Task) []Change {
	var changes []Change
	add := func(id, key, base, commit, landing string, phases []PhaseAttempt) {
		if landing != "" {
			for _, a := range snap.Merges {
				if a.ParentID == task.ID && a.SubtaskID == id && a.LandingCommit == landing && a.Status == "delivered" {
					base, commit = a.ExpectedCommit, landing
					break
				}
			}
		}
		if commit != "" && base != "" {
			changes = append(changes, Change{id, key, base, commit, phases})
		}
	}
	if len(task.Subtasks) == 0 {
		add("", "", task.BaseCommit, task.CandidateCommit, task.LandingCommit, task.Phases)
	}
	for _, sub := range task.Subtasks {
		add(sub.ID, sub.Key, sub.BaseCommit, sub.CandidateCommit, sub.LandingCommit, sub.Phases)
	}
	return changes
}

// Assignment describes an individual part of a routed request. Dependencies
// use the names in the proposed plan so readers can follow the order.
type Assignment struct {
	ID          string   `json:"id"`
	Key         string   `json:"key"`
	Deliverable string   `json:"deliverable"`
	Profile     string   `json:"profile"`
	Assignee    string   `json:"assignee"`
	Status      string   `json:"status"`
	DependsOn   []string `json:"depends_on,omitempty"`
}

func (t Task) Assignments() []Assignment {
	if len(t.Subtasks) == 0 {
		return nil
	}
	keys := make(map[string]string, len(t.Subtasks))
	for _, sub := range t.Subtasks {
		keys[sub.ID] = sub.Key
	}
	deps := make(map[string][]string)
	for _, dep := range t.Dependencies {
		if key, ok := keys[dep.DependsOn]; ok {
			deps[dep.SubtaskID] = append(deps[dep.SubtaskID], key)
		}
	}
	parts := make([]Assignment, 0, len(t.Subtasks))
	for _, sub := range t.Subtasks {
		slices.Sort(deps[sub.ID])
		status := sub.Status
		if sub.Held {
			status = "held"
		}
		if sub.NeedsInput {
			status = "needs_input"
		}
		parts = append(parts, Assignment{
			ID: sub.ID, Key: sub.Key, Deliverable: sub.Deliverable, Profile: sub.Profile,
			Assignee: assistantName(sub.Harness, sub.Profile), Status: status, DependsOn: deps[sub.ID],
		})
	}
	return parts
}
