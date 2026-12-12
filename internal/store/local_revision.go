package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"vibeq/internal/config"
)

// RequestLocalRevision parks just the selected change. The previous
// candidate is still readable, but no pending merge can consume it.
func (s *Store) RequestLocalRevision(d Decision, message string) error {
	message = strings.TrimSpace(message)
	if message == "" || !utf8.ValidString(message) || utf8.RuneCountInString(message) > 4000 || strings.IndexByte(message, 0) >= 0 {
		return errors.New("describe the revision in 1–4000 characters")
	}
	if d.Kind != "merge" || d.Candidate == "" {
		return ErrDiscussionChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := claimMerge(tx, d, true); err != nil {
		return err
	}
	now := Now()
	thread, err := json.Marshal([]Turn{{Role: "user", Actor: s.actor, Message: message, Candidate: d.Candidate}})
	if err != nil {
		return err
	}
	// A hosted request has its own PR revision workflow. A worker with a
	// prepared merge must finish or rebuild before the owner can revise it.
	res, err := tx.Exec(`INSERT INTO input_requests(id,parent_id,subtask_id,phase,blocked_transition,summary,evidence,status,created_at,discussion)
 SELECT ?,id,NULLIF(?,''),'revision','local_revision','Requested changes before merge',?,'approved',?,? FROM parents
 WHERE id=? AND delivery='' AND mode!=? AND NOT EXISTS
 (SELECT 1 FROM merge_attempts WHERE parent_id=? AND coalesce(subtask_id,'')=? AND status='open')`,
		NewID(), d.SubtaskID, message, now, string(thread), d.ParentID, config.VibeMax, d.ParentID, d.SubtaskID)
	if err := oneDecision(res, err); err != nil {
		return err
	}
	if d.SubtaskID != "" {
		if _, err = tx.Exec("UPDATE parents SET needs_input=1,updated_at=? WHERE id=?", now, d.ParentID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func oneDecision(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrDiscussionChanged
	}
	return nil
}

// FinishLocalRevision replaces the candidate only after both checks passed.
// On failure, return to the old candidate with a new decision ID. Never
// turn a reviewer comment into permission to merge the resulting version.
func (s *Store) FinishLocalRevision(in InputRequest, commit, evidence string, tokens *int) error {
	old := in.LastTurn().Candidate
	if old == "" || in.Status != "approved" || in.BlockedTransition != "local_revision" || commit == old {
		return ErrDiscussionChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	status := "passed"
	message := "A revised change is ready for review."
	if commit == "" {
		status = "failed"
		commit = old
		message = "The revision was unsuccessful. The previous version is still available."
	}
	if err := oneDecision(tx.Exec(`UPDATE input_requests SET status='resolved',resolved_at=?,discussion=json_insert(discussion,'$[#]',json_object('role','assistant','message',?))
 WHERE id=? AND parent_id=? AND coalesce(subtask_id,'')=? AND blocked_transition='local_revision' AND status='approved'
 AND json_extract(discussion,'$[#-1].candidate')=?`, now, message, in.ID, in.ParentID, in.SubtaskID, old)); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO phase_attempts(id,parent_id,subtask_id,phase,status,commit_id,evidence,tokens,started_at,finished_at)
 VALUES(?,?,NULLIF(?,''),'local_revision',?,?,?,?,?,?)`, NewID(), in.ParentID, in.SubtaskID, status, commit, evidence, tokens, in.CreatedAt, now); err != nil {
		return err
	}
	if in.SubtaskID != "" {
		if err := oneDecision(tx.Exec(`UPDATE subtasks SET candidate_commit=?,needs_input=0,updated_at=?
  WHERE id=? AND parent_id=? AND candidate_commit=? AND status='merge_pending' AND needs_input=1 AND merge_requested=0 AND held=0`,
			commit, now, in.SubtaskID, in.ParentID, old)); err != nil {
			return err
		}
	}
	if err := oneDecision(tx.Exec(`UPDATE parents SET candidate_commit=CASE WHEN ?='' THEN ? ELSE candidate_commit END,
 needs_input=EXISTS(SELECT 1 FROM input_requests WHERE parent_id=? AND status IN ('open','approved','planning')),updated_at=?
 WHERE id=? AND (?!='' OR (candidate_commit=? AND status='merge_pending' AND needs_input=1 AND merge_requested=0))`,
		in.SubtaskID, commit, in.ParentID, now, in.ParentID, in.SubtaskID, old)); err != nil {
		return err
	}
	return tx.Commit()
}

func RevisionNotice(phases []PhaseAttempt, candidate string) string {
	for i := len(phases) - 1; i >= 0; i-- {
		p := phases[i]
		if p.Phase == "local_revision" && p.CommitID == candidate {
			if p.Status == "failed" {
				return "Revision unsuccessful. This is the previous version."
			}
			if p.Status == "passed" {
				return "Revised after feedback."
			}
		}
	}
	return ""
}
