package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ConflictInfo pins the original request, the branch it collided with and
// the independently checked repair. Resolution is empty until checks finish.
type ConflictInfo struct {
	Base       string        `json:"base"`
	Candidate  string        `json:"candidate"`
	Target     string        `json:"target"`
	Paths      []string      `json:"paths"`
	Previous   []PriorChange `json:"previous,omitempty"`
	Resolution string        `json:"resolution,omitempty"`
	Warning    string        `json:"warning,omitempty"`
}

type PriorChange struct {
	Commit  string `json:"commit"`
	Task    string `json:"task,omitempty"`
	Subtask string `json:"subtask,omitempty"`
	Checked bool   `json:"checked,omitempty"`
}

func (s *Store) PriorChange(branch, commit string) (PriorChange, error) {
	item := PriorChange{Commit: commit}
	err := s.db.QueryRow(`SELECT parent_id,coalesce(subtask_id,'') FROM merge_attempts
		WHERE branch=? AND landing_commit=? AND expected_commit!=landing_commit AND status='delivered'
		ORDER BY closed_at DESC LIMIT 1`, branch, commit).Scan(&item.Task, &item.Subtask)
	if errors.Is(err, sql.ErrNoRows) {
		return item, nil
	}
	return item, err
}

func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrDiscussionChanged
	}
	return nil
}

func holdConflict(tx *sql.Tx, parent, child, candidate string) error {
	now := Now()
	if child == "" {
		return changedOne(tx.Exec(`UPDATE parents SET needs_input=1,merge_requested=0,updated_at=?
			WHERE id=? AND status='merge_pending' AND candidate_commit=? AND delivery=''`, now, parent, candidate))
	}
	if err := changedOne(tx.Exec(`UPDATE subtasks SET needs_input=1,merge_requested=0,updated_at=?
		WHERE id=? AND parent_id=? AND status='merge_pending' AND candidate_commit=?`, now, child, parent, candidate)); err != nil {
		return err
	}
	return changedOne(tx.Exec(`UPDATE parents SET needs_input=1,updated_at=? WHERE id=? AND delivery=''`, now, parent))
}

// OpenConflict gives the assistant a separate work slot, releasing the merge
// queue immediately. The default path still opens a conversation first.
func (s *Store) OpenConflict(parent, child string, c ConflictInfo, propose bool, evidence string) error {
	if c.Candidate == "" || c.Base == "" || c.Target == "" || len(c.Paths) == 0 {
		return fmt.Errorf("incomplete conflict details")
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := holdConflict(tx, parent, child, c.Candidate); err != nil {
		return err
	}
	transition, status := "merge", "open"
	if propose {
		transition, status = "conflict_fix", "planning"
	}
	if err := changedOne(tx.Exec(`INSERT INTO input_requests(id,parent_id,subtask_id,phase,blocked_transition,summary,evidence,status,created_at,conflict)
		SELECT ?,?,nullif(?,''),'merge',?,'merge conflict',?,?,?,? WHERE NOT EXISTS(
			SELECT 1 FROM input_requests WHERE parent_id=? AND coalesce(subtask_id,'')=? AND status IN ('open','planning','approved'))`,
		NewID(), parent, child, transition, evidence, status, Now(), string(raw), parent, child)); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestFix explicitly asks for a proposal. No amount of free-form
// feedback can authorize a proposed resolution to land.
func (s *Store) RequestFix(in InputRequest, guidance string) error {
	if in.Conflict == nil || in.Summary != "merge conflict" || in.Status != "open" || in.LastTurn().Role == "user" {
		return ErrDiscussionChanged
	}
	guidance = strings.TrimSpace(guidance)
	// Updating an existing draft should preserve the specific result
	// requested by the reviewer, even if the branch moved much later.
	if guidance == "" && in.Conflict.Resolution != "" {
		for i := len(in.Discussion) - 1; i >= 0; i-- {
			if turn := in.Discussion[i]; turn.Role == "user" {
				guidance = turn.Message
				break
			}
		}
	}
	if utf8.RuneCountInString(guidance) > 4000 || strings.ContainsRune(guidance, 0) {
		return fmt.Errorf("describe the fix in at most 4,000 characters")
	}
	if guidance == "" {
		guidance = "Propose a fix that preserves both changes."
	}
	turn, err := json.Marshal(Turn{Role: "user", Actor: s.actor, Message: guidance})
	if err != nil {
		return err
	}
	return changedOne(s.db.Exec(`UPDATE input_requests SET status='planning',blocked_transition='conflict_fix',
		discussion=json_insert(discussion,'$[#]',json(?)),conflict=json_remove(conflict,'$.resolution','$.warning')
		WHERE id=? AND parent_id=? AND coalesce(subtask_id,'')=? AND status='open' AND summary='merge conflict'
		AND json_array_length(discussion)=? AND json_extract(conflict,'$.candidate')=?
		AND json_extract(conflict,'$.target')=? AND coalesce(json_extract(conflict,'$.resolution'),'')=?`,
		string(turn), in.ID, in.ParentID, in.SubtaskID, len(in.Discussion), in.Conflict.Candidate, in.Conflict.Target, in.Conflict.Resolution))
}

func (s *Store) NextFix(busy []string) (InputRequest, bool, error) {
	in, err := scanInput(s.db.QueryRow(`SELECT `+inputCols+` FROM input_requests WHERE status='planning'
		AND blocked_transition='conflict_fix' AND parent_id NOT IN(SELECT value FROM json_each(?))
		ORDER BY created_at,rowid LIMIT 1`, busyParents(busy)))
	if errors.Is(err, sql.ErrNoRows) {
		return in, false, nil
	}
	return in, err == nil, err
}

// FinishFix can present a checked proposal, or report why no proposal is
// safe to approve. Preserve earlier attempts and human guidance in both cases.
func (s *Store) FinishFix(in InputRequest, c ConflictInfo, summary, evidence string) error {
	if in.Conflict == nil || in.Conflict.Candidate != c.Candidate || c.Target == "" || summary == "" || in.Status != "planning" {
		return ErrDiscussionChanged
	}
	turn := Turn{Role: "notice", Message: summary}
	if c.Resolution != "" {
		turn = Turn{Role: "assistant", Message: "Review the proposed fix. Keep it or describe what should change.",
			Action: "apply_fix", Proposal: summary, Target: c.Target, Candidate: c.Candidate, Resolution: c.Resolution}
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return changedOne(s.db.Exec(`UPDATE input_requests SET status='open',conflict=?,evidence=?,
		discussion=json_insert(discussion,'$[#]',json(?))
		WHERE id=? AND parent_id=? AND coalesce(subtask_id,'')=? AND blocked_transition='conflict_fix'
		AND status='planning' AND json_array_length(discussion)=? AND json_extract(conflict,'$.candidate')=?`,
		string(data), evidence, string(raw), in.ID, in.ParentID, in.SubtaskID, len(in.Discussion), c.Candidate))
}

// Only an exact, explicitly accepted proposal can override the original
// landing. A newer conflict decision supersedes all prior ones.
func (s *Store) ApprovedFix(parent, child string) (InputRequest, bool, error) {
	in, err := scanInput(s.db.QueryRow(`SELECT `+inputCols+` FROM input_requests WHERE parent_id=?
		AND coalesce(subtask_id,'')=? AND summary='merge conflict' ORDER BY created_at DESC,rowid DESC LIMIT 1`, parent, child))
	if errors.Is(err, sql.ErrNoRows) {
		return in, false, nil
	}
	if err != nil {
		return in, false, err
	}
	return in, in.Status == "resolved" && in.Response == "apply_fix" && in.Conflict != nil && in.Conflict.Resolution != "", nil
}

// Reopen a decision if either input has moved. Keep the old proposal in the
// conversation and require a new approval, even if the new pair merges cleanly.
func (s *Store) InvalidateFix(in InputRequest, base, candidate, target, message string) error {
	if in.Conflict == nil || in.Conflict.Resolution == "" {
		return ErrDiscussionChanged
	}
	c := ConflictInfo{Base: base, Candidate: candidate, Target: target, Paths: in.Conflict.Paths}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	notice, err := json.Marshal(Turn{Role: "notice", Message: message})
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := holdConflict(tx, in.ParentID, in.SubtaskID, candidate); err != nil {
		return err
	}
	if err := changedOne(tx.Exec(`UPDATE input_requests SET status='open',response=NULL,resolved_at=NULL,
		discussion=json_insert(discussion,'$[#]',json(?)),conflict=?,evidence=?
		WHERE id=? AND status='resolved' AND response='apply_fix' AND json_extract(conflict,'$.resolution')=?`,
		string(notice), string(data), message, in.ID, in.Conflict.Resolution)); err != nil {
		return err
	}
	return tx.Commit()
}

// Changes puts the proposed repair first, then the two original sides.
func (c ConflictInfo) Changes(child string) []Change {
	var edits []Change
	if c.Resolution != "" {
		edits = append(edits, Change{ChildID: child, Label: "Proposed fix", Base: c.Target, Commit: c.Resolution})
	}
	return append(edits,
		Change{ChildID: child, Label: "Original request", Base: c.Base, Commit: c.Candidate},
		Change{ChildID: child, Label: "Changes already on the branch", Base: c.Base, Commit: c.Target})
}
