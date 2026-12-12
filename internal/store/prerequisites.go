package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// A task-level prerequisite is satisfied by the merged code. Opening a
// pull request can finish the upstream author's job before this point.
type Prerequisite struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	NeedsInput bool   `json:"needs_input,omitempty"`
}

func (t Task) WaitingOn() []string {
	var missing []string
	for _, p := range t.Prerequisites {
		if p.Status != "complete" {
			missing = append(missing, p.Title)
		}
	}
	return missing
}

const prerequisitesReady = `NOT EXISTS (SELECT 1 FROM task_dependencies d JOIN parents required ON required.id=d.required_id
	WHERE d.parent_id=p.id AND required.status!='complete')`

var ErrPrerequisitesChanged = errors.New("This request changed or already started. Refresh it before changing the order.")

// A worker can choose a queued task just as a person adds a prerequisite.
// Claim the task only if the version picked is still ready to start.
func (s *Store) StartWork(p Parent) (bool, error) {
	res, err := s.db.Exec(`UPDATE parents AS p SET status='running',updated_at=? WHERE id=? AND status='queued'
		AND updated_at=? AND needs_input=0 AND `+prerequisitesReady, Now(), p.ID, p.UpdatedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) SetPrerequisites(task Parent, ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE parents SET updated_at=? WHERE id=? AND updated_at=? AND status IN ('backlog','queued','paused')
		AND routed=0 AND needs_input=0`, Now(), task.ID, task.UpdatedAt)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrPrerequisitesChanged
	}
	if _, err := tx.Exec("DELETE FROM task_dependencies WHERE parent_id=?", task.ID); err != nil {
		return err
	}
	if err := linkTasks(tx, task.ID, ids); err != nil {
		return err
	}
	return tx.Commit()
}

func linkTasks(tx *sql.Tx, id string, after []string) error {
	seen := map[string]bool{}
	for _, other := range after {
		if seen[other] {
			continue
		}
		seen[other] = true
		var matches, cycle, cancelled bool
		err := tx.QueryRow(`WITH RECURSIVE ancestors(node) AS (
			SELECT ? UNION SELECT d.required_id FROM task_dependencies d JOIN ancestors a ON d.parent_id=a.node
		) SELECT p.target_branch=upstream.target_branch AND lower(p.github_project)=lower(upstream.github_project)
			AND (p.delivery='')=(upstream.delivery=''), EXISTS(SELECT 1 FROM ancestors WHERE node=?), upstream.status='cancelled'
			FROM parents p JOIN parents upstream ON upstream.id=? WHERE p.id=?`, other, id, other, id).Scan(&matches, &cycle, &cancelled)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("could not find prerequisite %q", other)
		}
		if err != nil {
			return err
		}
		if cancelled {
			return errors.New("restore the cancelled request before making another one wait for it")
		}
		if !matches {
			return errors.New("choose requests that merge into the same project and branch")
		}
		if cycle {
			return errors.New("these requests would wait for each other. Choose a different order")
		}
		if _, err := tx.Exec(`INSERT INTO task_dependencies(parent_id,required_id) VALUES(?,?)`, id, other); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) HasPrerequisites(id string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_dependencies WHERE parent_id=?)`, id).Scan(&ok)
	return ok, err
}

// RequiredRevisions includes all delivered parts, so rewritten history
// cannot silently remove an earlier step just before work or delivery.
func (s *Store) RequiredRevisions(id string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT CASE
		WHEN p.status!='complete' THEN ''
		WHEN p.delivery!='' THEN coalesce(pub.merge_commit,'')
		ELSE coalesce(nullif(s.landing_commit,''),p.landing_commit,'') END
		FROM task_dependencies d JOIN parents p ON p.id=d.required_id
		LEFT JOIN subtasks s ON s.parent_id=p.id AND s.status='complete' AND p.delivery=''
		LEFT JOIN publications pub ON pub.parent_id=p.id AND pub.state='merged' AND p.delivery!=''
		WHERE d.parent_id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var commits []string
	for rows.Next() {
		var commit string
		if err := rows.Scan(&commit); err != nil {
			return nil, err
		}
		if strings.TrimSpace(commit) == "" {
			return nil, errors.New("a prerequisite has no confirmed merge yet")
		}
		commits = append(commits, commit)
	}
	return commits, rows.Err()
}

func (s *Store) SetPrerequisiteBase(id, commit string) error {
	res, err := s.db.Exec(`UPDATE parents SET base_commit=?,updated_at=? WHERE id=? AND status='running' AND routed=0
		AND candidate_commit IS NULL AND EXISTS(SELECT 1 FROM task_dependencies WHERE parent_id=parents.id)`, commit, Now(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrPrerequisitesChanged
	}
	return nil
}
