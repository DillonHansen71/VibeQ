package store

import (
	"database/sql"
	"errors"
	"fmt"
)

type BatchPosition struct {
	Success  string `json:"success,omitempty"`
	ID       string `json:"id"`
	Position int    `json:"position"`
	Size     int    `json:"size"`
}

type BatchReceipt struct {
	ID    string   `json:"batch_id"`
	Tasks []string `json:"task_ids"`
}

type BatchEntry struct {
	Success string
	Task    Parent
	After   []string
}

// The first card reserves the sender's request ID for the entire batch.
// All cards and links use the same write transaction, so another worker
// cannot start the first request before later ones have been validated.
func (s *Store) SubmitBatch(entries []BatchEntry, key, hash string) (BatchReceipt, error) {
	if len(entries) == 0 {
		return BatchReceipt{}, errors.New("include at least one request")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return BatchReceipt{}, err
	}
	defer tx.Rollback()
	receipt := BatchReceipt{ID: NewID(), Tasks: make([]string, 0, len(entries))}
	first := entries[0].Task
	for i, entry := range entries {
		task := entry.Task
		if task.Requester != first.Requester || task.BotScope != first.BotScope || task.TargetBranch != first.TargetBranch || task.Project != first.Project || task.Delivery != first.Delivery {
			return BatchReceipt{}, errors.New("all batch entries need the same requester and destination")
		}
		var claim, digest string
		if i == 0 {
			claim, digest = key, hash
		}
		inserted, err := insertParent(tx, task, claim, digest)
		if err != nil {
			return BatchReceipt{}, fmt.Errorf("request %d: %w", i+1, err)
		}
		if !inserted {
			if err := tx.Rollback(); err != nil {
				return BatchReceipt{}, err
			}
			return s.BatchByKey(first.Requester, key, hash)
		}
		if err := linkTasks(tx, task.ID, entry.After); err != nil {
			return BatchReceipt{}, fmt.Errorf("request %d: %w", i+1, err)
		}
		if _, err := tx.Exec("INSERT INTO task_batches(parent_id,batch_id,position,size,success) VALUES(?,?,?,?,?)", task.ID, receipt.ID, i+1, len(entries), entry.Success); err != nil {
			return BatchReceipt{}, err
		}
		receipt.Tasks = append(receipt.Tasks, task.ID)
	}
	if err := tx.Commit(); err != nil {
		return BatchReceipt{}, err
	}
	return receipt, nil
}

func (s *Store) BatchByKey(requester, key, hash string) (BatchReceipt, error) {
	id, err := s.RequestID(requester, key, hash)
	if err != nil || id == "" {
		return BatchReceipt{}, err
	}
	var batch string
	if err := s.db.QueryRow("SELECT batch_id FROM task_batches WHERE parent_id=? AND position=1", id).Scan(&batch); err != nil {
		return BatchReceipt{}, err
	}
	return s.Batch(batch)
}

// Batch returns the original submission order regardless of subsequent
// status, branch updates, plan revisions or changes in queue order.
func (s *Store) Batch(id string) (BatchReceipt, error) {
	rows, err := s.db.Query("SELECT parent_id FROM task_batches WHERE batch_id=? ORDER BY position", id)
	if err != nil {
		return BatchReceipt{}, err
	}
	defer rows.Close()
	out := BatchReceipt{ID: id}
	for rows.Next() {
		var task string
		if err := rows.Scan(&task); err != nil {
			return BatchReceipt{}, err
		}
		out.Tasks = append(out.Tasks, task)
	}
	if err := rows.Err(); err != nil {
		return BatchReceipt{}, err
	}
	if len(out.Tasks) == 0 {
		return BatchReceipt{}, sql.ErrNoRows
	}
	return out, nil
}

// Starting a partial batch never queues a previously started card twice.
func (s *Store) StartBatch(id, branch, base string) (int, error) {
	if branch == "" || base == "" {
		return 0, errors.New("select a valid destination")
	}
	res, err := s.db.Exec(`UPDATE parents SET base_commit=?,status='queued',updated_at=?
 WHERE target_branch=? AND status='backlog' AND id IN (SELECT parent_id FROM task_batches WHERE batch_id=?)`, base, Now(), branch, id)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// OpenPrompts limits duplicate detection to work visible to this caller.
// It never searches a second bot connection on the caller's behalf.
func (s *Store) OpenPrompts(branch, project, scope string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT id,prompt FROM parents WHERE target_branch=? AND lower(github_project)=lower(?)
 AND status NOT IN ('complete','failed','cancelled')
 AND (?='' OR id IN (SELECT parent_id FROM task_delegations WHERE scope=?)) ORDER BY created_at,id`, branch, project, scope, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, prompt string
		if err := rows.Scan(&id, &prompt); err != nil {
			return nil, err
		}
		out[id] = prompt
	}
	return out, rows.Err()
}
