package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// A validation request moves from planning to open (human review) or approved
// (automatic repair). Worker restarts resume from the persisted decision.
func (s *Store) QueueRepair(parent, child, phase, summary, evidence string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	_, err = tx.Exec(`INSERT INTO input_requests(id,parent_id,subtask_id,phase,blocked_transition,summary,evidence,status,created_at)
		VALUES(?,?,NULLIF(?,''),?,'rework_plan',?,?,'planning',?)`, NewID(), parent, child, phase, summary, evidence, now)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE parents SET needs_input=1,merge_requested=0 WHERE id=?`, parent); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE subtasks SET needs_input=1,merge_requested=0 WHERE id=?`, child); err != nil {
		return err
	}
	// A previously prepared landing must never be delivered after repair.
	if _, err = tx.Exec(`UPDATE merge_attempts SET status='rebuild',closed_at=? WHERE parent_id=? AND IFNULL(subtask_id,'')=? AND status='open'`, now, parent, child); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) NextRepair(busy []string) (InputRequest, bool, error) {
	in, err := scanInput(s.db.QueryRow(`SELECT `+inputCols+` FROM input_requests WHERE parent_id NOT IN (SELECT value FROM json_each(?)) AND ((blocked_transition='rework_plan' AND status IN ('planning','approved')) OR (blocked_transition='local_revision' AND status='approved')) ORDER BY created_at LIMIT 1`, busyParents(busy)))
	if errors.Is(err, sql.ErrNoRows) {
		return in, false, nil
	}
	return in, err == nil, err
}

func (s *Store) AutomaticRepairs(parent, child string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM input_requests WHERE parent_id=? AND IFNULL(subtask_id,'')=? AND blocked_transition='rework_plan' AND response='automatic'`, parent, child).Scan(&n)
	return n, err
}

func (s *Store) SetRepairProposal(in InputRequest, evidence string, automatic bool) error {
	status, response := "open", ""
	if automatic {
		status, response = "approved", "automatic"
	}
	_, err := s.db.Exec(`UPDATE input_requests SET id=?,status=?,response=?,evidence=?,discussion=CASE WHEN discussion='[]' THEN discussion ELSE json_insert(discussion,'$[#]',json_object('role','event','message','A new repair plan is ready.')) END WHERE id=?`, NewID(), status, response, evidence, in.ID)
	return err
}

func (s *Store) RepairError(in InputRequest, errMsg string) error {
	_, err := s.db.Exec(`UPDATE input_requests SET status='open',blocked_transition='repair_error',summary=?,evidence=?,discussion=CASE WHEN discussion='[]' THEN discussion ELSE json_insert(discussion,'$[#]',json_object('role','event','message','Repair paused again.')) END WHERE id=?`, errMsg, in.Evidence, in.ID)
	return err
}

// CommitRepair makes the new candidate runnable and records its evidence in a
// single transaction. Other blocked children retain their own input requests.
func (s *Store) CommitRepair(in InputRequest, commit, output string, tokens *int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	res, err := tx.Exec(`UPDATE input_requests SET status='resolved',resolved_at=? WHERE id=? AND status='approved'`, now, in.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("repair decision changed")
	}
	if _, err = tx.Exec(`INSERT INTO phase_attempts(id,parent_id,subtask_id,phase,status,commit_id,evidence,tokens,started_at,finished_at) VALUES (?,?,NULLIF(?,''),'rework','passed',?,?,?,?,?)`, NewID(), in.ParentID, in.SubtaskID, commit, output, tokens, now, now); err != nil {
		return err
	}
	if in.SubtaskID != "" {
		if _, err = tx.Exec(`UPDATE subtasks SET candidate_commit=?,needs_input=0,merge_requested=0,status='running',updated_at=? WHERE id=?`, commit, now, in.SubtaskID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE parents SET candidate_commit=CASE WHEN ?='' THEN ? ELSE candidate_commit END,status='running', merge_requested=0,needs_input=EXISTS(SELECT 1 FROM input_requests WHERE parent_id=? AND status IN ('open','approved','planning')),updated_at=? WHERE id=?`, in.SubtaskID, commit, in.ParentID, now, in.ParentID); err != nil {
		return err
	}
	return tx.Commit()
}

// FailedRepair preserves the consumed attempt and routes the failure back to
// planning. Automatic attempts count even when the repair command itself fails.
func (s *Store) FailedRepair(in InputRequest, message, output string, tokens *int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	if _, err = tx.Exec(`INSERT INTO phase_attempts(id,parent_id,subtask_id,phase,status,evidence,tokens,started_at,finished_at) VALUES(?,?,NULLIF(?,''),'rework','failed',?,?,?,?)`, NewID(), in.ParentID, in.SubtaskID, output, tokens, now, now); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE input_requests SET status='resolved',resolved_at=? WHERE id=?`, now, in.ID); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO input_requests(id,parent_id,subtask_id,phase,blocked_transition,summary,evidence,status,created_at)
		VALUES(?,?,NULLIF(?,''),?,'rework_plan',?,?,'planning',?)`, NewID(), in.ParentID, in.SubtaskID, in.Phase, message, in.Evidence+"\nRepair failed: "+output, now); err != nil {
		return err
	}
	return tx.Commit()
}
