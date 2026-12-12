package store

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"time"
	"unicode"
)

//go:embed events.sql
var eventSchema string

type Event struct {
	Sequence int64  `json:"sequence"`
	Task     string `json:"task"`
	Subtask  string `json:"subtask,omitempty"`
	Kind     string `json:"kind"`
	Step     string `json:"step,omitempty"`
	Status   string `json:"status"`
	Source   string `json:"source,omitempty"`
	Revision string `json:"revision,omitempty"`
	At       string `json:"at"`
}

// WaitEvents holds no read transaction between polls. A quiet project can
// keep a reader waiting while submissions and approvals still commit.
func (s *Store) WaitEvents(ctx context.Context, q EventQuery, wait time.Duration) (EventPage, error) {
	if wait <= 0 {
		return s.Events(ctx, q)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		page, err := s.Events(ctx, q)
		if err != nil || len(page.Events) > 0 {
			return page, err
		}
		select {
		case <-ctx.Done():
			return page, ctx.Err()
		case <-timer.C:
			return s.Events(ctx, q)
		case <-tick.C:
		}
	}
}

type EventQuery struct {
	BotScope        string
	Task, Requester string
	After           int64
	Limit           int
}

type EventPage struct {
	Events  []Event `json:"events"`
	Cursor  int64   `json:"cursor"`
	HasMore bool    `json:"has_more"`
}

func (s *Store) EventCursor() (int64, error) {
	var seq int64
	err := s.db.QueryRow("SELECT coalesce(max(sequence),0) FROM activity_events").Scan(&seq)
	return seq, err
}

// Events returns a stable, bounded page in commit order. A cursor only
// advances past delivered events. Reissuing a request is safe after a lost
// response or if another worker commits while a client reads the page.
func (s *Store) Events(ctx context.Context, q EventQuery) (EventPage, error) {
	page := EventPage{Events: []Event{}, Cursor: q.After}
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Limit < 1 || q.Limit > 500 || q.After < 0 {
		return page, fmt.Errorf("choose 1–500 events and a non-negative cursor")
	}
	where := []string{"sequence>?"}
	args := []any{q.After}
	if q.Task != "" {
		where = append(where, "parent_id=?")
		args = append(args, q.Task)
	}
	if q.Requester != "" {
		where = append(where, "parent_id IN (SELECT id FROM parents WHERE requester=?)")
		args = append(args, q.Requester)
	}
	if q.BotScope != "" {
		where = append(where, "parent_id IN (SELECT parent_id FROM task_delegations WHERE scope=?)")
		args = append(args, q.BotScope)
	}
	return s.eventPage(ctx, page, q.Limit, strings.Join(where, " AND ")+" ORDER BY sequence", args)
}

// Timeline pages backwards, leaving the selected entry in place when
// newer activity arrives. Only failures interrupt the highlights view.
func (s *Store) Timeline(task string, before int64, all bool) (EventPage, error) {
	where := "parent_id=?"
	args := []any{task}
	if before > 0 {
		where += " AND sequence<?"
		args = append(args, before)
	}
	if !all {
		where += " AND (kind!='phase' OR status='failed')"
	}
	return s.eventPage(context.Background(), EventPage{Events: []Event{}}, 100, where+" ORDER BY sequence DESC", args)
}

func (s *Store) eventPage(ctx context.Context, page EventPage, limit int, where string, args []any) (EventPage, error) {
	query := `SELECT sequence,parent_id,subtask_id,kind,step,status,source,revision,occurred_at
		FROM activity_events WHERE ` + where + " LIMIT ?"
	rows, err := s.db.QueryContext(ctx, query, append(args, limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Events) == limit {
			page.HasMore = true
			break
		}
		var e Event
		if err := rows.Scan(&e.Sequence, &e.Task, &e.Subtask, &e.Kind, &e.Step, &e.Status, &e.Source, &e.Revision, &e.At); err != nil {
			return page, err
		}
		page.Events = append(page.Events, e)
		page.Cursor = e.Sequence
	}
	return page, rows.Err()
}

// Label intentionally uses no free-form project text. Detailed activity and
// the current inbox remain the source of task instructions and decisions.
func (e Event) Label() string {
	if e.Kind == "approval" {
		return "Approved · " + strings.ReplaceAll(e.Step, "_", " ") + " · " + e.Source
	}
	name := map[string]string{
		"followup": "Follow-up", "priority": "Priority", "assignee": "Assistant",
		"task": "Request", "assignment": "Part", "question": "Decision", "merge": "Local merge",
		"publication": "GitHub", "review": "Pull request", "phase": "Step", "dependency": "Prerequisite",
	}[e.Kind]
	status := strings.ReplaceAll(e.Status, "_", " ")
	if e.Kind == "review" && e.Step != "" && e.Step != "none" {
		status += " · checks " + e.Step
	} else if e.Step != "" {
		name += " · " + strings.ReplaceAll(e.Step, "_", " ")
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return -1
		}
		return r
	}, name+" · "+status)
}
