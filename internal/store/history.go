package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// HistoryEntry is a searchable record of one request. Only user-facing
// outcomes and conversations are included, never configuration or tool logs.
type HistoryEntry struct {
	Batch           *BatchPosition `json:"batch,omitempty"`
	Related         []TaskLink     `json:"related,omitempty"`
	Reviews         []ReviewLink   `json:"reviews,omitempty"`
	ID              string         `json:"id"`
	Title           string         `json:"title"`
	Branch          string         `json:"branch"`
	Requester       string         `json:"requester,omitempty"`
	Assignee        string         `json:"assignee"`
	Progress        string         `json:"progress"`
	UpdatedAt       string         `json:"updated_at"`
	Guidance        []Guidance     `json:"guidance,omitempty"`
	Outcomes        []string       `json:"outcomes,omitempty"`
	Discussion      []string       `json:"discussion,omitempty"`
	Files           []string       `json:"files,omitempty"`
	FilesIncomplete bool           `json:"files_incomplete,omitempty"`
	Details         string         `json:"details,omitempty"`
	Checks          []CheckResult  `json:"checks,omitempty"`
	Approvals       []Approval     `json:"approvals,omitempty"`
}

type Approval struct {
	Action   string `json:"action"`
	By       string `json:"by"`
	At       string `json:"at"`
	Sequence int64  `json:"sequence"`
}

// History keeps the most recently changed tasks first, including updates
// to a child or a decision that did not change the parent timestamp.
func (s *Store) History(snap Snapshot) ([]HistoryEntry, error) {
	out := make([]HistoryEntry, 0, len(snap.Tasks))
	idx := make(map[string]int, len(snap.Tasks))
	for _, t := range snap.Tasks {
		stamp := t.UpdatedAt
		for _, p := range t.Phases {
			stamp = max(stamp, p.StartedAt, p.FinishedAt)
		}
		for _, sub := range t.Subtasks {
			stamp = max(stamp, sub.UpdatedAt)
			for _, p := range sub.Phases {
				stamp = max(stamp, p.StartedAt, p.FinishedAt)
			}
		}
		for _, r := range t.Reviews {
			stamp = max(stamp, r.UpdatedAt)
		}
		for _, p := range t.Publications {
			stamp = max(stamp, p.UpdatedAt)
		}
		title, details, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		idx[t.ID] = len(out)
		outcomes, guidance := t.resultNotes()
		out = append(out, HistoryEntry{Batch: t.Batch, Guidance: guidance, Related: t.Related, Reviews: t.Reviews, ID: t.ID, Title: title, Details: details, Branch: t.TargetBranch, Requester: t.Requester, Assignee: t.Assignee(), Progress: t.Progress(), UpdatedAt: stamp, Outcomes: outcomes, Checks: t.Checks()})
	}
	rows, err := s.db.Query(`SELECT parent_id,coalesce(resolved_at,created_at),discussion,coalesce(response,''),
		coalesce((SELECT max(sequence) FROM activity_events WHERE kind='question' AND source=i.id),0)
		FROM input_requests i ORDER BY coalesce(resolved_at,created_at) DESC,rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, stamp, raw, response string
		var ref int64
		if err := rows.Scan(&id, &stamp, &raw, &response, &ref); err != nil {
			return nil, err
		}
		i, ok := idx[id]
		if !ok {
			continue
		}
		entry := &out[i]
		entry.UpdatedAt = max(stamp, entry.UpdatedAt)
		var turns []Turn
		if err := json.Unmarshal([]byte(raw), &turns); err != nil {
			return nil, err
		}
		for _, turn := range turns {
			if turn.Role != "assistant" && turn.Role != "user" {
				continue
			}
			who := "Assistant"
			if turn.Role == "user" {
				who = "You"
				if turn.Actor != "" {
					who = "Bot · " + turn.Actor
				}
			}
			line := who + " · " + turn.Message
			if turn.Proposal != "" {
				line += " · " + turn.Proposal
			}
			if ref > 0 {
				line += fmt.Sprintf(" · #%d", ref)
			}
			entry.Discussion = append(entry.Discussion, line)
		}
		if strings.HasPrefix(response, "revision: ") || response == "approved" {
			entry.Discussion = append(entry.Discussion, "Plan · "+response)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	approvals, err := s.db.Query(`SELECT parent_id,step,source,occurred_at,sequence FROM activity_events WHERE kind='approval' ORDER BY sequence DESC`)
	if err != nil {
		return nil, err
	}
	defer approvals.Close()
	for approvals.Next() {
		var id string
		var a Approval
		if err := approvals.Scan(&id, &a.Action, &a.By, &a.At, &a.Sequence); err != nil {
			return nil, err
		}
		if i, ok := idx[id]; ok {
			out[i].Approvals = append(out[i].Approvals, a)
			out[i].UpdatedAt = max(a.At, out[i].UpdatedAt)
		}
	}
	if err := approvals.Err(); err != nil {
		return nil, err
	}
	// A newly linked follow-up or a discussion turn can change a task
	// without touching the parent's updated_at.
	latest, err := s.db.Query(`SELECT parent_id,occurred_at FROM activity_events WHERE sequence IN
		(SELECT max(sequence) FROM activity_events GROUP BY parent_id)`)
	if err != nil {
		return nil, err
	}
	defer latest.Close()
	for latest.Next() {
		var id, at string
		if err := latest.Scan(&id, &at); err != nil {
			return nil, err
		}
		if i, ok := idx[id]; ok {
			out[i].UpdatedAt = max(out[i].UpdatedAt, at)
		}
	}
	if err := latest.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b HistoryEntry) int { return strings.Compare(b.UpdatedAt, a.UpdatedAt) })
	return out, nil
}
