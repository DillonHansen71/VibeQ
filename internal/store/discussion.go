package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const inputCols = "id,parent_id,IFNULL(subtask_id,''),phase,blocked_transition,summary,IFNULL(evidence,''),status,IFNULL(response,''),created_at,IFNULL(resolved_at,''),discussion,conflict"

type Turn struct {
	Actor      string `json:"actor,omitempty"`
	Role       string `json:"role"`
	Message    string `json:"message"`
	Action     string `json:"action,omitempty"`
	Proposal   string `json:"proposal,omitempty"`
	Candidate  string `json:"candidate,omitempty"`
	Target     string `json:"target,omitempty"`
	Resolution string `json:"resolution,omitempty"`
}

func (in InputRequest) LastTurn() Turn {
	if len(in.Discussion) == 0 {
		return Turn{}
	}
	return in.Discussion[len(in.Discussion)-1]
}

// Only the recorded transition determines which actions the assistant may offer.
func (in InputRequest) Actions() []string {
	switch {
	case in.BlockedTransition == "conflict_fix":
		if in.Conflict != nil && in.Conflict.Resolution != "" {
			return []string{"apply_fix"}
		}
		return nil
	case in.BlockedTransition == "rework_plan":
		return []string{"apply_repair"}
	case in.Phase == "plan":
		return []string{"approve_plan", "revise_plan"}
	case in.BlockedTransition == "repair_error":
		return []string{"plan_repair"}
	case in.Summary == "merge conflict" || in.Phase == "rework" && in.BlockedTransition == "rework" && (in.Summary == "rework exhausted" || in.Summary == "rework command is not configured"):
		return []string{"resolve_conflict"}
	default:
		return []string{"retry"}
	}
}

var ErrDiscussionChanged = errors.New("This question has changed. Read the latest message before replying.")

func (s *Store) NextDiscussion(busy []string) (InputRequest, bool, error) {
	in, err := scanInput(s.db.QueryRow(`SELECT `+inputCols+` FROM input_requests WHERE status='open' AND blocked_transition!='conflict_fix'
		AND parent_id NOT IN (SELECT value FROM json_each(?))
		AND coalesce(json_extract(discussion,'$[#-1].role'),'user') IN ('user','event')
		ORDER BY created_at,id LIMIT 1`, busyParents(busy)))
	if errors.Is(err, sql.ErrNoRows) {
		return in, false, nil
	}
	return in, err == nil, err
}

// A turn and the transition it authorizes commit together. Two open TUIs,
// a restarting worker, or an automatically resolved checkout cannot replay it.
func (s *Store) addTurn(in InputRequest, turn Turn, decision *Turn) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if decision != nil {
		turn.Candidate, turn.Target = decision.Candidate, decision.Target
		turn.Resolution = decision.Resolution
		turn.Action, turn.Proposal = decision.Action, decision.Proposal
	}
	encoded, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE input_requests SET discussion=json_insert(discussion,'$[#]',json(?))
		WHERE id=? AND parent_id=? AND status='open' AND json_array_length(discussion)=? AND phase=? AND blocked_transition=? AND summary=? AND coalesce(evidence,'')=?`,
		string(encoded), in.ID, in.ParentID, len(in.Discussion), in.Phase, in.BlockedTransition, in.Summary, in.Evidence)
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
	if decision != nil {
		if err := enactDecision(tx, in, *decision); err != nil {
			return err
		}
		revision := decision.Resolution
		if revision == "" {
			revision = decision.Candidate
		}
		if err := s.recordApproval(tx, in.ParentID, in.SubtaskID, decision.Action, revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Reply(in InputRequest, message string) error {
	message = strings.TrimSpace(message)
	if message == "" || in.LastTurn().Role == "user" {
		return fmt.Errorf("wait for the assistant's reply")
	}
	if in.BlockedTransition == "conflict_fix" {
		return s.RequestFix(in, message)
	}
	return s.addTurn(in, Turn{Role: "user", Actor: s.actor, Message: message}, nil)
}

func (s *Store) AcceptDecision(in InputRequest) error {
	if in.FixNotice != "" {
		return errors.New(in.FixNotice)
	}
	last := in.LastTurn()
	if last.Role != "assistant" || last.Proposal == "" {
		return fmt.Errorf("there is no next step to accept yet")
	}
	return s.addTurn(in, Turn{Role: "user", Actor: s.actor, Message: "I agree. Go ahead."}, &last)
}

func (s *Store) Answer(in InputRequest, answer Turn, agreed bool) error {
	if in.BlockedTransition == "conflict_fix" {
		return ErrDiscussionChanged
	}
	var decision *Turn
	if agreed && len(in.Discussion) >= 2 && in.LastTurn().Role == "user" {
		previous := in.Discussion[len(in.Discussion)-2]
		if in.LastTurn().Actor != "" {
			// A model interpreting a bot reply must never turn permission
			// to discuss a request into approval for another action.
			answer.Message = "This reply was saved. The proposal still needs separate approval."
			answer.Action, answer.Proposal = previous.Action, previous.Proposal
			answer.Target, answer.Candidate = previous.Target, previous.Candidate
			return s.addTurn(in, answer, nil)
		}
		if previous.Role == "assistant" && previous.Proposal != "" && (answer.Action == "" || (answer.Action == previous.Action && answer.Proposal == previous.Proposal)) {
			decision = &previous
		}
	}
	return s.addTurn(in, answer, decision)
}

func enactDecision(tx *sql.Tx, in InputRequest, choice Turn) error {
	if in.BlockedTransition == "conflict_fix" {
		c := in.Conflict
		if choice.Action != "apply_fix" || c == nil || c.Resolution == "" || c.Candidate != choice.Candidate || c.Target != choice.Target || c.Resolution != choice.Resolution {
			return ErrDiscussionChanged
		}
		var matching bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM input_requests
			WHERE id=? AND blocked_transition='conflict_fix' AND status='open'
			AND json_extract(conflict,'$.candidate')=? AND json_extract(conflict,'$.target')=?
			AND json_extract(conflict,'$.resolution')=? AND json_extract(discussion,'$[#-2].resolution')=?)`,
			in.ID, c.Candidate, c.Target, c.Resolution, c.Resolution).Scan(&matching); err != nil {
			return err
		}
		if !matching {
			return ErrDiscussionChanged
		}
	}
	if (!slices.Contains(in.Actions(), choice.Action) && !(choice.Action == "retry" && in.LastTurn().Role == "notice" && in.Phase != "plan" && in.BlockedTransition != "rework_plan")) || choice.Proposal == "" {
		return fmt.Errorf("this next step is unavailable for the current question")
	}
	switch choice.Action {
	case "revise_plan":
		return respondPlanTx(tx, in.ParentID, in.ID, choice.Proposal)
	case "approve_plan", "apply_repair":
		if _, err := tx.Exec(`UPDATE input_requests SET evidence=coalesce(evidence,'') || char(10) || ? WHERE id=?`, "Agreed next step: "+choice.Proposal, in.ID); err != nil {
			return err
		}
		return respondPlanTx(tx, in.ParentID, in.ID, "")
	case "plan_repair":
		_, err := tx.Exec(`UPDATE input_requests SET status='planning',blocked_transition='rework_plan',response=? WHERE id=?`, choice.Proposal, in.ID)
		return err
	}
	now := Now()
	if _, err := tx.Exec(`UPDATE input_requests SET status='resolved',response=?,resolved_at=? WHERE id=?`, choice.Action, now, in.ID); err != nil {
		return err
	}
	if in.SubtaskID != "" {
		if _, err := tx.Exec(`UPDATE subtasks SET needs_input=EXISTS(SELECT 1 FROM input_requests WHERE subtask_id=? AND status IN ('open','approved','planning')),
			merge_requested=status='merge_pending',updated_at=? WHERE id=?`, in.SubtaskID, now, in.SubtaskID); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`UPDATE parents SET needs_input=EXISTS(SELECT 1 FROM input_requests WHERE parent_id=? AND status IN ('open','approved','planning')),
		merge_requested=CASE WHEN ?='' AND status='merge_pending' THEN 1 ELSE merge_requested END,updated_at=? WHERE id=?`, in.ParentID, in.SubtaskID, now, in.ParentID)
	return err
}

// An agreed conflict resolution runs on the conflicted checkout and goes
// through the same landing checks as any other merge.
func (s *Store) AgreedConflict(parent, child, candidate, tip string) (string, error) {
	var agreed string
	err := s.db.QueryRow(`SELECT coalesce((SELECT CASE WHEN response='resolve_conflict' AND json_extract(discussion,'$[#-1].candidate')=? AND json_extract(discussion,'$[#-1].target')=? THEN json_extract(discussion,'$[#-1].proposal') END FROM input_requests WHERE parent_id=? AND coalesce(subtask_id,'')=?
		AND (summary='merge conflict' OR phase='rework') ORDER BY created_at DESC,rowid DESC LIMIT 1),'')`, candidate, tip, parent, child).Scan(&agreed)
	return agreed, err
}

// PastDiscussions is loaded only when someone opens task activity.
func (s *Store) PastDiscussions(parent string) ([]InputRequest, error) {
	rows, err := s.db.Query(`SELECT `+inputCols+` FROM input_requests WHERE parent_id=? AND status='resolved' AND discussion!='[]' ORDER BY resolved_at DESC,rowid DESC`, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []InputRequest
	for rows.Next() {
		in, err := scanInput(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, in)
	}
	return result, rows.Err()
}

// The offline fallback retries only the selected request. A repair planner
// failure must go back to planning, even when the assistant is unavailable.
func (s *Store) RetryQuestion(in InputRequest) error {
	if in.BlockedTransition == "conflict_fix" {
		return s.RequestFix(in, "")
	}
	if in.LastTurn().Role != "notice" || in.Phase == "plan" || in.BlockedTransition == "rework_plan" {
		return ErrDiscussionChanged
	}
	action := "retry"
	if in.BlockedTransition == "repair_error" {
		action = "plan_repair"
	}
	return s.addTurn(in, Turn{Role: "user", Message: "Try this step again."}, &Turn{Action: action, Proposal: "Retry the paused step."})
}

// RetryGuidance supplies accepted instructions to the next assistant while
// preserving the user's original task and the inputs to acceptance checks.
func (s *Store) RetryGuidance(parent, child string) (string, error) {
	var guidance string
	err := s.db.QueryRow(`SELECT coalesce(group_concat(char(10)||'Agreed next step: '||json_extract(discussion,'$[#-1].proposal'),'' ORDER BY resolved_at,rowid),'') FROM input_requests
		WHERE parent_id=? AND coalesce(subtask_id,'')=? AND status='resolved' AND response='retry' AND phase!='merge'`, parent, child).Scan(&guidance)
	return guidance, err
}
