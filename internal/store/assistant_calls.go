package store

import "fmt"

const limitReached = "Time limit reached · "

// Only the program name and chosen time go in the question. Command
// output is private activity and must not become a decision summary.
type CallTimeout struct {
	Name    string
	Minutes int
}

func (e CallTimeout) Error() string {
	return fmt.Sprintf("%s%s · %d min. Choose more time in /limits or retry this step.", limitReached, e.Name, e.Minutes)
}

// AssistantCall records only live scheduling metadata. Calls contain no
// executable paths, credentials, task prompts or raw assistant output.
type AssistantCall struct {
	Task      string `json:"task_id"`
	Name      string `json:"assistant"`
	Step      string `json:"step"`
	QueuedAt  string `json:"queued_at"`
	StartedAt string `json:"started_at,omitempty"`
	Minutes   int    `json:"timeout_minutes,omitempty"`
}

func (c AssistantCall) Waiting() bool { return c.StartedAt == "" }

func (s *Store) RecordCall(c AssistantCall) error {
	_, err := s.db.Exec(`INSERT INTO assistant_calls(parent_id,assistant,step,queued_at,started_at,minutes)
		VALUES(?,?,?,?,?,?) ON CONFLICT(parent_id) DO UPDATE SET assistant=excluded.assistant,step=excluded.step,
		queued_at=excluded.queued_at,started_at=excluded.started_at,minutes=excluded.minutes`,
		c.Task, c.Name, c.Step, c.QueuedAt, c.StartedAt, c.Minutes)
	return err
}

func (s *Store) EndCall(task string) error {
	_, err := s.db.Exec("DELETE FROM assistant_calls WHERE parent_id=?", task)
	return err
}

func (s *Store) ActiveCalls(task string) ([]AssistantCall, error) {
	query := "SELECT parent_id,assistant,step,queued_at,started_at,minutes FROM assistant_calls"
	var args []any
	if task != "" {
		query += " WHERE parent_id=?"
		args = append(args, task)
	}
	rows, err := s.db.Query(query+" ORDER BY queued_at,parent_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssistantCall{}
	for rows.Next() {
		var c AssistantCall
		if err := rows.Scan(&c.Task, &c.Name, &c.Step, &c.QueuedAt, &c.StartedAt, &c.Minutes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
