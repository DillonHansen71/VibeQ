package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Transcript is a read-only conversation reference. A timeline event
// identifies the thread. It never authorizes a response or approval.
type Transcript struct {
	Reference int64  `json:"reference"`
	Task      string `json:"task_id"`
	Title     string `json:"title"`
	Phase     string `json:"phase"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updated_at"`
	Turns     []Turn `json:"messages"`
}

type TranscriptQuery struct {
	Scope, Task, Text string
	Reference, Before int64
	Limit             int
}

// Transcripts reads only visible discussion turns. Filter by ownership in
// SQL before inspecting text. Neither underlying evidence nor logs are read.
func (s *Store) Transcripts(ctx context.Context, q TranscriptQuery) ([]Transcript, error) {
	if q.Limit < 1 || q.Limit > 50 || q.Reference < 0 || q.Before < 0 || q.Scope != "" && len(q.Scope) != 64 {
		return nil, fmt.Errorf("choose a valid discussion reference and page size")
	}
	if q.Reference == 0 && q.Scope == "" && q.Task == "" {
		return nil, fmt.Errorf("choose a request or discussion")
	}
	where := []string{"e.kind='question'", "i.discussion!='[]'"}
	var args []any
	if q.Task != "" {
		where = append(where, "i.parent_id=?")
		args = append(args, q.Task)
	}
	if q.Scope != "" {
		where = append(where, "i.parent_id IN (SELECT parent_id FROM task_delegations WHERE scope=?)")
		args = append(args, q.Scope)
	}
	source := "e.source"
	if q.Reference > 0 {
		source = "coalesce((SELECT current_id FROM discussion_refs WHERE old_id=e.source),e.source)"
		where = append(where, "e.sequence=?")
		args = append(args, q.Reference)
	} else {
		where = append(where, `e.sequence=(SELECT max(sequence) FROM activity_events WHERE kind='question' AND source=i.id)`)
	}
	if q.Before > 0 {
		where = append(where, "e.sequence<?")
		args = append(args, q.Before)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.sequence,i.parent_id,p.prompt,i.phase,i.status,
  coalesce((SELECT occurred_at FROM activity_events WHERE kind='question' AND source=i.id ORDER BY sequence DESC LIMIT 1),i.created_at),i.discussion
 FROM input_requests i JOIN parents p ON p.id=i.parent_id
 JOIN activity_events e ON e.parent_id=i.parent_id AND `+source+`=i.id
 WHERE `+strings.Join(where, " AND ")+` ORDER BY e.sequence DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []Transcript{}
	needle := strings.ToLower(strings.TrimSpace(q.Text))
	for rows.Next() {
		var r Transcript
		var raw string
		if err := rows.Scan(&r.Reference, &r.Task, &r.Title, &r.Phase, &r.Status, &r.UpdatedAt, &raw); err != nil {
			return nil, err
		}
		r.Title, _, _ = strings.Cut(strings.TrimSpace(r.Title), "\n")
		var turns []Turn
		if err := json.Unmarshal([]byte(raw), &turns); err != nil {
			return nil, err
		}
		matched := needle == ""
		for _, turn := range turns {
			if turn.Role != "user" && turn.Role != "assistant" {
				continue
			}
			if matchesText(turn.Message, needle) || matchesText(turn.Proposal, needle) {
				matched = true
			}
			r.Turns = append(r.Turns, Turn{Role: turn.Role, Actor: turn.Actor, Message: turn.Message, Proposal: turn.Proposal, Action: turn.Action})
		}
		if matched && len(r.Turns) > 0 {
			records = append(records, r)
			if len(records) == q.Limit {
				break
			}
		}
	}
	return records, rows.Err()
}
