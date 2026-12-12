package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// OverlapReport compares saved revisions, without reading a live worktree,
// following a review link, choosing a winner or changing merge order.
type OverlapReport struct {
	Compared   int          `json:"compared"`
	Incomplete int          `json:"incomplete"`
	Truncated  bool         `json:"truncated"`
	Files      []SharedFile `json:"files"`
}

type SharedFile struct {
	File    string        `json:"file"`
	Branch  string        `json:"branch"`
	Project string        `json:"github_project,omitempty"`
	Edits   []PendingEdit `json:"edits"`
}

type PendingEdit struct {
	TaskID    string `json:"task_id"`
	PartID    string `json:"subtask_id,omitempty"`
	Title     string `json:"title"`
	Part      string `json:"part,omitempty"`
	Assistant string `json:"assistant"`
	Base      string `json:"base"`
	Commit    string `json:"commit"`
	ReviewURL string `json:"review_url,omitempty"`
	Fix       bool   `json:"proposed_fix,omitempty"`
}

func (e PendingEdit) WorkID() string { return cmp.Or(e.PartID, e.TaskID) }

func (e PendingEdit) Label() string {
	label := e.Title
	if e.Part != "" {
		label += " · " + e.Part
	}
	if e.Fix {
		label += " · Proposed fix"
	}
	return label
}

type editLocation struct {
	project, branch string
}

type pendingChange struct {
	editLocation
	PendingEdit
}

// Use the last local version up for delivery, including requests that met
// their "open PRs" finish line but haven't actually merged. Never substitute
// an old PR head for an outside edit awaiting a fresh check.
func pendingChanges(snap store.Snapshot) ([]pendingChange, int) {
	fixes := map[string]*store.ConflictInfo{}
	for _, in := range snap.Inputs {
		if in.Status == "open" && in.BlockedTransition == "conflict_fix" && in.Conflict != nil && in.Conflict.Resolution != "" {
			fixes[cmp.Or(in.SubtaskID, in.ParentID)] = in.Conflict
		}
	}
	var pending []pendingChange
	unavailable := 0
	for _, t := range snap.Tasks {
		if t.Status == "cancelled" || t.Status == "complete" || t.Status == "failed" {
			continue
		}
		title, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		location := editLocation{strings.ToLower(t.Project), t.TargetBranch}
		add := func(child int) {
			scope := t
			var part, key string
			status, base, commit, landing := t.Status, t.BaseCommit, t.CandidateCommit, t.LandingCommit
			if child >= 0 {
				s := &t.Subtasks[child]
				scope.Subtasks = t.Subtasks[child : child+1]
				part, key = s.ID, s.Key
				status, base, commit, landing = s.Status, s.BaseCommit, s.CandidateCommit, s.LandingCommit
			}
			if landing != "" || status == "complete" || status == "failed" || status == "cancelled" {
				return
			}
			e := PendingEdit{TaskID: t.ID, PartID: part, Title: title, Part: key, Base: base, Commit: commit}
			if p, ok := t.Publication(e.WorkID()); ok {
				switch p.State {
				case "closed", "merged", "verifying", "verify_failed":
					return
				case "changed", "rechecking":
					unavailable++
					return
				}
				e.Base, e.Commit, e.ReviewURL = p.BaseCommit, p.Candidate, p.URL
			} else if c := fixes[e.WorkID()]; c != nil && c.Candidate == commit {
				e.Base, e.Commit, e.Fix = c.Target, c.Resolution, true
			}
			if e.Commit != "" {
				e.Assistant = scope.Assignee()
				pending = append(pending, pendingChange{location, e})
			}
		}
		if len(t.Subtasks) == 0 {
			add(-1)
		}
		for i := range t.Subtasks {
			add(i)
		}
	}
	return pending, unavailable
}

func SharedFiles(repo string, snap store.Snapshot, taskID string) OverlapReport {
	pending, unavailable := pendingChanges(snap)
	ranges := make([]gitx.RevisionRange, len(pending))
	for i, e := range pending {
		ranges[i] = gitx.RevisionRange{Base: e.Base, Commit: e.Commit}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	found := gitx.ChangedPaths(ctx, repo, ranges)
	type pathKey struct {
		editLocation
		file string
	}
	// Group by destination and path. Even a file touched by all tasks has
	// just one row, instead of every possible pair of requests.
	index := map[pathKey][]int{}
	report := OverlapReport{Files: []SharedFile{}, Incomplete: unavailable}
	remaining := 100_000
	for i, e := range pending {
		paths, ok := found[ranges[i]]
		if !ok || paths.Incomplete {
			report.Incomplete++
		} else {
			report.Compared++
		}
		for _, file := range paths.Files {
			if remaining == 0 {
				report.Truncated = true
				break
			}
			key := pathKey{e.editLocation, file}
			index[key] = append(index[key], i)
			remaining--
		}
	}
	for key, ids := range index {
		if len(ids) < 2 || taskID != "" && !slices.ContainsFunc(ids, func(i int) bool { return pending[i].TaskID == taskID }) {
			continue
		}
		row := SharedFile{File: key.file, Branch: key.branch, Project: key.project, Edits: make([]PendingEdit, len(ids))}
		for i, id := range ids {
			row.Edits[i] = pending[id].PendingEdit
		}
		report.Files = append(report.Files, row)
	}
	slices.SortFunc(report.Files, func(a, b SharedFile) int {
		return cmp.Or(cmp.Compare(len(b.Edits), len(a.Edits)), cmp.Compare(a.Project, b.Project), cmp.Compare(a.Branch, b.Branch), cmp.Compare(a.File, b.File))
	})
	return report
}
