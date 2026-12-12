package store

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type ReadingPosition struct {
	Seen   int64  `json:"seen"`
	Latest int64  `json:"latest"`
	SeenAt string `json:"seen_at,omitempty"`
}

func (s *Store) ReadingPosition() (p ReadingPosition, err error) {
	err = s.db.QueryRow(`SELECT coalesce((SELECT seen_through FROM recap_position WHERE id=1),0),
 coalesce((SELECT max(sequence) FROM activity_events),0),coalesce((SELECT seen_at FROM recap_position WHERE id=1),'')`).Scan(&p.Seen, &p.Latest, &p.SeenAt)
	return
}

// MarkSeen acknowledges exactly the window the caller displayed. A stale
// terminal cannot move the cursor backwards or consume newer activity.
func (s *Store) MarkSeen(through int64) error {
	latest, err := s.EventCursor()
	if err != nil {
		return err
	}
	if through < 0 || through > latest {
		return fmt.Errorf("use a cursor returned by this project's recap")
	}
	_, err = s.db.Exec(`INSERT INTO recap_position(id,seen_through,seen_at) VALUES(1,?,?)
 ON CONFLICT(id) DO UPDATE SET seen_through=excluded.seen_through,seen_at=excluded.seen_at
 WHERE recap_position.seen_through<excluded.seen_through`, through, Now())
	return err
}

type Recap struct {
	After     int64       `json:"after"`
	Cursor    int64       `json:"cursor"`
	Decisions int         `json:"decisions"`
	Finished  int         `json:"finished"`
	Updates   []RecapItem `json:"updates"`
}

type RecapItem struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Branch    string     `json:"branch"`
	Requester string     `json:"requester,omitempty"`
	Assignee  string     `json:"assignee"`
	Status    string     `json:"status"`
	Progress  string     `json:"progress"`
	Count     int        `json:"events"`
	Failed    int        `json:"failed_steps,omitempty"`
	Finished  bool       `json:"finished,omitempty"`
	Last      Event      `json:"latest"`
	Decisions []Decision `json:"decisions,omitempty"`
	Outcome   []string   `json:"outcome,omitempty"`
}

func (r RecapItem) Highlight() string {
	switch {
	case len(r.Decisions) > 0:
		return r.Decisions[0].Message
	case r.Finished && len(r.Outcome) > 0:
		return strings.Join(r.Outcome, " · ")
	case r.Last.Kind == "task" || r.Last.Kind == "merge" && r.Finished:
		return r.Progress
	default:
		return r.Last.Label()
	}
}

// RecapAfter folds a burst of events into one row per request. Fix the
// upper bound before reading outcomes, so later changes to current status
// can also appear in the next recap.
func (s *Store) RecapAfter(after int64) (Recap, error) {
	through, err := s.EventCursor()
	if err != nil {
		return Recap{}, err
	}
	if after < 0 || after > through {
		return Recap{}, fmt.Errorf("use a cursor returned by this project's recap")
	}
	recap := Recap{After: after, Cursor: through, Updates: []RecapItem{}}
	if through == after {
		return recap, nil
	}
	rows, err := s.db.Query(`WITH updates AS (
 SELECT parent_id,max(sequence) last_seq,count(*) total,
 sum(kind='phase' AND status='failed') failures,
 max(kind='task' AND status IN ('complete','published')) finished
 FROM activity_events WHERE sequence>? AND sequence<=? GROUP BY parent_id)
 SELECT e.sequence,e.parent_id,e.subtask_id,e.kind,e.step,e.status,e.source,e.revision,e.occurred_at,u.total,u.failures,u.finished
 FROM updates u JOIN activity_events e ON e.sequence=u.last_seq ORDER BY e.sequence DESC`, after, through)
	if err != nil {
		return Recap{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var r RecapItem
		e := &r.Last
		if err := rows.Scan(&e.Sequence, &e.Task, &e.Subtask, &e.Kind, &e.Step, &e.Status, &e.Source, &e.Revision, &e.At, &r.Count, &r.Failed, &r.Finished); err != nil {
			return Recap{}, err
		}
		r.ID = e.Task
		recap.Updates = append(recap.Updates, r)
	}
	if err := rows.Err(); err != nil {
		return Recap{}, err
	}
	snap, err := s.Snapshot()
	if err != nil {
		return Recap{}, err
	}
	byTask := make(map[string]*Task, len(snap.Tasks))
	for i := range snap.Tasks {
		byTask[snap.Tasks[i].ID] = &snap.Tasks[i]
	}
	decisions := map[string][]Decision{}
	for _, d := range snap.Inbox() {
		decisions[d.ParentID] = append(decisions[d.ParentID], d)
	}
	for i := range recap.Updates {
		r := &recap.Updates[i]
		t := byTask[r.ID]
		if t == nil {
			return Recap{}, fmt.Errorf("request changed while reading activity. Refresh the recap")
		}
		r.Title, _, _ = strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		r.Requester, r.Branch, r.Assignee = t.Requester, t.TargetBranch, t.Assignee()
		r.Status, r.Progress, r.Outcome = t.Status, t.Progress(), t.Outcomes()
		r.Decisions = decisions[r.ID]
		recap.Decisions += len(r.Decisions)
		r.Finished = r.Finished && t.Stage() == "Done"
		if r.Finished {
			recap.Finished++
		}
	}
	slices.SortStableFunc(recap.Updates, func(a, b RecapItem) int { return cmp.Compare(a.rank(), b.rank()) })
	return recap, nil
}

func (r RecapItem) rank() int {
	if len(r.Decisions) > 0 {
		return 0
	}
	if r.Finished {
		return 1
	}
	return 2
}
