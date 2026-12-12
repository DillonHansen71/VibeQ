package store

import (
	"context"
	"slices"
	"strings"
)

// RequestCounts keeps cards and decisions distinct. One routed task can
// have several questions. A published task can meet its finish line and
// still have an outstanding PR decision.
type RequestCounts struct {
	Total      int `json:"total"`
	Open       int `json:"open"`
	Done       int `json:"done"`
	Saved      int `json:"saved"`
	Paused     int `json:"paused"`
	Cancelled  int `json:"cancelled"`
	NeedsInput int `json:"needs_input"`
	Decisions  int `json:"decisions"`
}

func (c *RequestCounts) Count(t Task, decisions int) {
	c.Total++
	switch t.Stage() {
	case "Done":
		c.Done++
	case "Cancelled":
		c.Cancelled++
	default:
		c.Open++
	}
	if t.Status == "backlog" {
		c.Saved++
	}
	if t.Status == "paused" {
		c.Paused++
	}
	if decisions > 0 {
		c.NeedsInput++
		c.Decisions += decisions
	}
}

func (s Snapshot) DecisionCounts() map[string]int {
	return CountDecisions(s.Inbox())
}

func CountDecisions(items []Decision) map[string]int {
	counts := map[string]int{}
	for _, d := range items {
		counts[d.ParentID]++
	}
	return counts
}

// BatchCards is for the local project owner. Bot connections must always
// use DelegatedCards with the caller's scope, even with a known batch ID.
func (s *Store) BatchCards(ctx context.Context, batch string) (Snapshot, error) {
	if batch == "" {
		return s.cardList(ctx, `id IN (SELECT parent_id FROM task_batches)`)
	}
	return s.cardList(ctx, `id IN (SELECT parent_id FROM task_batches WHERE batch_id=?)`, batch)
}

type BatchGroup struct {
	ID    string
	Tasks []*Task
	RequestCounts
}

// BatchGroups keeps the submitted order of cards within each group.
// The counts come from the same inbox the caller is showing.
func (s Snapshot) BatchGroups(decisions map[string]int) []BatchGroup {
	var groups []BatchGroup
	index := map[string]int{}
	for i := range s.Tasks {
		t := &s.Tasks[i]
		if t.Batch == nil {
			continue
		}
		id := t.Batch.ID
		if _, ok := index[id]; !ok {
			index[id] = len(groups)
			groups = append(groups, BatchGroup{ID: id})
		}
		g := &groups[index[id]]
		g.Tasks = append(g.Tasks, t)
		g.Count(*t, decisions[t.ID])
	}
	for _, g := range groups {
		slices.SortFunc(g.Tasks, func(a, b *Task) int { return a.Batch.Position - b.Batch.Position })
	}
	slices.SortStableFunc(groups, func(a, b BatchGroup) int { return strings.Compare(b.Tasks[0].CreatedAt, a.Tasks[0].CreatedAt) })
	return groups
}

func (s Snapshot) BatchTaskIDs(batch string) map[string]bool {
	ids := map[string]bool{}
	for i := range s.Tasks {
		t := &s.Tasks[i]
		if t.Batch != nil && t.Batch.ID == batch {
			ids[t.ID] = true
		}
	}
	return ids
}
