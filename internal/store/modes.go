package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SkipPhases records the mode decision once per phase and commit across restarts.
func (s *Store) SkipPhases(parent, child, commit string, phases ...string) error {
	for _, phase := range phases {
		now := Now()
		_, err := s.db.Exec(`INSERT INTO phase_attempts
			(id,parent_id,subtask_id,phase,status,commit_id,evidence,started_at,finished_at)
			SELECT ?,?,NULLIF(?,''),?,'skipped',?,'Skipped in Vibe MAX',?,?
			WHERE NOT EXISTS (SELECT 1 FROM phase_attempts WHERE parent_id=? AND IFNULL(subtask_id,'')=?
				AND phase=? AND status='skipped' AND commit_id=?)`,
			NewID(), parent, child, phase, commit, now, now, parent, child, phase, commit)
		if err != nil {
			return err
		}
	}
	return nil
}

// RespondPlan applies a decision to the open proposal atomically. A revision
// discards only tentative routing. No implementation can start before approval.
func (s *Store) RespondPlan(parent, expectedRequest, feedback string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var request, plan string
	err = tx.QueryRow(`SELECT id,evidence FROM input_requests WHERE parent_id=? AND phase='plan' AND status='open'`, parent).Scan(&request, &plan)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("no plan awaiting approval")
	}
	if err != nil {
		return err
	}
	if expectedRequest != "" && request != expectedRequest {
		return fmt.Errorf("the proposal changed; review the current plan")
	}
	now := Now()
	response := "approved"
	if feedback == "" {
		_, err = tx.Exec(`INSERT INTO phase_attempts (id,parent_id,phase,status,evidence,started_at,finished_at) VALUES (?,?,'plan','passed',?,?,?)`, NewID(), parent, plan, now, now)
		if err != nil {
			return err
		}
	} else {
		response = "revision: " + feedback
		for _, query := range []string{
			`DELETE FROM dependencies WHERE subtask_id IN (SELECT id FROM subtasks WHERE parent_id=?)`,
			`DELETE FROM subtasks WHERE parent_id=?`,
			`DELETE FROM criteria WHERE parent_id=?`,
		} {
			if _, err := tx.Exec(query, parent); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE parents SET routed=0,prompt=prompt || char(10) || ? WHERE id=?`, "Plan revision: "+feedback, parent); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE input_requests SET status='resolved',response=?,resolved_at=? WHERE id=?`, response, now, request); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE parents SET needs_input=0,updated_at=? WHERE id=?`, now, parent); err != nil {
		return err
	}
	return tx.Commit()
}

func (in InputRequest) IsCheckoutBlock() bool {
	return in.Phase == "merge" && strings.HasPrefix(in.Summary, "target branch ") && strings.Contains(in.Summary, " is checked out at ")
}

// RecoveryHint also describes blockers saved by older workers.
func (in InputRequest) RecoveryHint() string {
	if in.Phase == "plan" {
		return "Review the proposed work and acceptance criteria below."
	}
	if in.IsCheckoutBlock() {
		return "VibeQ resumes automatically when the target has at most one clean checkout. Finish any Git operation and save local changes when ready."
	}
	return "Correct the reported problem, then retry the blocked step."
}

// RecentTaskSummaries gives the planner bounded context from the target branch.
func (s *Store) RecentTaskSummaries(id, branch string) (string, error) {
	rows, err := s.db.Query(`SELECT substr(prompt,1,200),status,coalesce(landing_commit,'') FROM parents
		WHERE id!=? AND target_branch=? ORDER BY updated_at DESC LIMIT 20`, id, branch)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var summary strings.Builder
	for rows.Next() {
		var prompt, status, landing string
		if err := rows.Scan(&prompt, &status, &landing); err != nil {
			return "", err
		}
		if landing != "" {
			status += " landed " + landing
		}
		fmt.Fprintf(&summary, "%s: %s\n", status, strings.Join(strings.Fields(prompt), " "))
	}
	return summary.String(), rows.Err()
}
