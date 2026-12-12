package store

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// DeliveryItem is an observation, never an approval. Only rows that link
// to a current inbox decision can be acted on.
type DeliveryItem struct {
	Requester  string   `json:"requester,omitempty"`
	ParentID   string   `json:"parent_id"`
	SubtaskID  string   `json:"subtask_id,omitempty"`
	SubtaskKey string   `json:"subtask_key,omitempty"`
	Title      string   `json:"title"`
	Branch     string   `json:"branch"`
	Project    string   `json:"github_project,omitempty"`
	ReviewURL  string   `json:"review_url,omitempty"`
	Candidate  string   `json:"candidate,omitempty"`
	DecisionID string   `json:"decision_id,omitempty"`
	Position   int      `json:"position,omitempty"`
	Status     string   `json:"status"`
	WaitingOn  []string `json:"waiting_on,omitempty"`
	Dependents []string `json:"dependents,omitempty"`
	Unblocks   []string `json:"unblocks,omitempty"`
	UpdatedAt  string   `json:"updated_at"`
}

func (item DeliveryItem) WorkID() string { return cmp.Or(item.SubtaskID, item.ParentID) }

func (item DeliveryItem) Label() string {
	if item.Position > 0 {
		return fmt.Sprintf("%d · %s", item.Position, item.Status)
	}
	return item.Status
}

func (item DeliveryItem) Detail() string {
	if len(item.WaitingOn) > 0 {
		return "Waiting for " + strings.Join(item.WaitingOn, ", ")
	}
	if s := (Decision{Dependents: item.Dependents, Unblocks: item.Unblocks}).Impact(); s != "" {
		return s
	}
	if item.ReviewURL != "" {
		return item.ReviewURL
	}
	if item.Project != "" {
		return "GitHub · " + item.Project + " → " + item.Branch
	}
	if item.Position > 0 {
		return "Local merge into " + item.Branch + " · Checks use the latest project"
	}
	if item.DecisionID != "" {
		return "Open to review this decision"
	}
	return "Local change for " + item.Branch
}

// DeliveryQueue projects the same ordering as NextLanding for independent
// ready work. Positions are estimates. Activity in another worker slot,
// branch movement or a fresh decision may change the order.
func (snap Snapshot) DeliveryQueue() []DeliveryItem {
	decisions := map[string]Decision{}
	for _, d := range snap.Inbox() {
		work := cmp.Or(d.SubtaskID, d.ParentID)
		if _, ok := decisions[work]; !ok {
			decisions[work] = d
		}
	}
	preparing := map[string]string{}
	for _, in := range snap.Inputs {
		if activity := in.WorkerActivity(); activity != "" {
			preparing[cmp.Or(in.SubtaskID, in.ParentID)] = activity
		}
	}
	type reservation struct{ work, label string }
	reserved := map[string]reservation{}
	labels := map[string]string{}
	for _, task := range snap.Tasks {
		name, _, _ := strings.Cut(strings.TrimSpace(task.Prompt), "\n")
		labels[task.ID] = name
		for _, sub := range task.Subtasks {
			labels[sub.ID] = name + " · " + sub.Key
		}
	}
	for _, m := range snap.Merges {
		if m.Status == "open" {
			work := cmp.Or(m.SubtaskID, m.ParentID)
			reserved[m.Branch] = reservation{work, cmp.Or(labels[work], work)}
		}
	}
	ready, review, waiting := []DeliveryItem{}, []DeliveryItem{}, []DeliveryItem{}
	project := snap.taskImpact()
	for _, task := range snap.Tasks {
		if task.Status == "complete" || task.Status == "cancelled" || (task.Status == "paused" || task.Status == "backlog") && len(project.waitedBy[task.ID]) == 0 {
			continue
		}
		impact := task.combinedImpact(project)
		add := func(child, key, status, candidate, stamp string, requested, needsInput, held bool) {
			if status == "complete" {
				return
			}
			work := cmp.Or(child, task.ID)
			p, hosted := task.Publication(work)
			d, deciding := decisions[work]
			if p.State == "merged" {
				return
			}
			if !hosted && status != "merge_pending" && len(impact.waiting[child]) == 0 && len(impact.waitedBy[child]) == 0 && !held {
				return
			}
			title, _, _ := strings.Cut(strings.TrimSpace(task.Prompt), "\n")
			row := DeliveryItem{Requester: task.Requester, ParentID: task.ID, SubtaskID: child, SubtaskKey: key, Title: title, Branch: task.TargetBranch,
				Project: task.Project, ReviewURL: p.URL, Candidate: candidate, DecisionID: d.ID,
				WaitingOn: impact.waiting[child], Dependents: impact.waitedBy[child], Unblocks: impact.releases[child], UpdatedAt: stamp}
			if p.UpdatedAt != "" {
				row.UpdatedAt = p.UpdatedAt
			}
			lock := reserved[task.TargetBranch]
			switch {
			case deciding:
				row.Status = d.deliveryStatus()
				row.UpdatedAt = d.WaitingFrom
				review = append(review, row)
				return
			case preparing[work] != "":
				row.Status = preparing[work]
			case needsInput:
				row.Status = "Waiting for a reply"
			case held || len(row.WaitingOn) > 0:
				row.Status = "Waiting"
			case hosted:
				row.Status = p.deliveryStatus()
			case status == "merge_pending" && requested:
				if lock.work != "" && lock.work != work {
					row.Status = "Branch busy"
					row.WaitingOn = []string{lock.label}
				} else {
					row.Status = "Queued"
					if lock.work == work {
						row.Status = "Finishing"
					}
					ready = append(ready, row)
					return
				}
			case status == "queued":
				row.Status = "Ready to start"
			case status == "paused":
				row.Status = "Paused"
			case status == "backlog":
				row.Status = "Saved for later"
			default:
				row.Status = "Working"
			}
			waiting = append(waiting, row)
		}
		if len(task.Subtasks) == 0 {
			add("", "", task.Status, task.CandidateCommit, task.UpdatedAt, task.MergeRequested, task.NeedsInput, false)
		}
		for _, sub := range task.Subtasks {
			add(sub.ID, sub.Key, sub.Status, sub.CandidateCommit, sub.UpdatedAt, sub.MergeRequested, sub.NeedsInput, sub.Held)
		}
	}
	order := func(a, b DeliveryItem) int {
		return cmp.Or(strings.Compare(a.UpdatedAt, b.UpdatedAt), strings.Compare(a.ParentID, b.ParentID), strings.Compare(a.SubtaskID, b.SubtaskID))
	}
	slices.SortFunc(ready, order)
	slices.SortFunc(review, order)
	slices.SortFunc(waiting, order)
	for i := range ready {
		ready[i].Position = i + 1
	}
	return append(append(ready, review...), waiting...)
}

func (d Decision) deliveryStatus() string {
	switch d.Kind {
	case "merge":
		return "Approve merge"
	case "publish":
		return "Publish PR"
	case "conflict":
		if d.Action == "apply_fix" {
			return "Review fix"
		}
		if d.Action == "propose_fix" {
			return "Refresh fix"
		}
		return "Conflict"
	case "pull_request":
		if d.Action == "merge_github" {
			return "Merge PR"
		}
		return "Review PR"
	}
	return "Needs input"
}

func (p Publication) deliveryStatus() string {
	switch p.State {
	case "publishing", "approved":
		return "Publishing"
	case "watching":
		return "PR open"
	case "revising":
		return "Revising"
	case "merging", "confirming":
		return "Merging PR"
	case "verifying", "rechecking", "validating":
		return "Checking"
	}
	return "Review PR"
}
