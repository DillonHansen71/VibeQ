package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const subtaskCols = `id, parent_id, key, deliverable, prompt, profile, harness, model, effort, status,
	base_commit, IFNULL(candidate_commit, ''), IFNULL(landing_commit, ''), check_text, corrects,
	required, corrective, held, needs_input, merge_requested, created_at, updated_at`

func scanSubtask(row scanner) (Subtask, error) {
	var s Subtask
	var required, corrective, held, needs, merge int
	err := row.Scan(&s.ID, &s.ParentID, &s.Key, &s.Deliverable, &s.Prompt, &s.Profile, &s.Harness, &s.Model, &s.Effort, &s.Status,
		&s.BaseCommit, &s.CandidateCommit, &s.LandingCommit, &s.CheckText, &s.Corrects,
		&required, &corrective, &held, &needs, &merge, &s.CreatedAt, &s.UpdatedAt)
	s.Required = required != 0
	s.Corrective = corrective != 0
	s.Held = held != 0
	s.NeedsInput = needs != 0
	s.MergeRequested = merge != 0
	return s, err
}

func (s *Store) MarkRouted(id, profile string) error {
	_, err := s.db.Exec(`UPDATE parents SET routed = 1, profile = ?, status = 'running', updated_at = ? WHERE id = ?`,
		profile, Now(), id)
	return err
}

// SaveRouting persists subtasks, dependencies, and the parent check in one transaction.
// A second call is a no-op once the parent is already routed.
func (s *Store) SaveRouting(parentID, profile, parentCheck string, subs []Subtask, proposal ...Criterion) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var routed int
	if err := tx.QueryRow(`SELECT routed FROM parents WHERE id = ?`, parentID).Scan(&routed); err != nil {
		return err
	}
	if routed != 0 {
		return nil
	}
	now := Now()
	ids := map[string]string{}
	for i := range subs {
		if subs[i].ID == "" {
			subs[i].ID = NewID()
		}
		ids[subs[i].Key] = subs[i].ID
		sub := subs[i]
		if _, err := tx.Exec(`INSERT INTO subtasks (
			id, parent_id, deliverable, profile, status, candidate_commit, created_at, updated_at,
			key, prompt, harness, model, effort, base_commit, landing_commit, required, corrective, held,
			needs_input, merge_requested, check_text, corrects
		) VALUES (?, ?, ?, ?, 'queued', NULL, ?, ?, ?, ?, ?, ?, ?, '', NULL, ?, ?, 0, 0, 0, ?, ?)`,
			sub.ID, parentID, sub.Deliverable, sub.Profile, now, now,
			sub.Key, sub.Prompt, sub.Harness, sub.Model, sub.Effort,
			boolInt(sub.Required), boolInt(sub.Corrective), sub.CheckText, sub.Corrects); err != nil {
			return err
		}
	}
	for _, sub := range subs {
		for _, key := range sub.DependsOn {
			depID, ok := ids[key]
			if !ok {
				return fmt.Errorf("dependency %s is not a deliverable", key)
			}
			if _, err := tx.Exec(`INSERT INTO dependencies (subtask_id, depends_on) VALUES (?, ?)`, ids[sub.Key], depID); err != nil {
				return err
			}
		}
	}
	for _, c := range proposal {
		if c.Text == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO criteria (id,parent_id,kind,text,hash) VALUES (?,?,?,?,?)`, NewID(), parentID, c.Kind, c.Text, Hash(c.Text)); err != nil {
			return err
		}
	}
	if parentCheck != "" {
		raw, _ := json.Marshal([]string{"sh", "-c", parentCheck})
		if _, err := tx.Exec(`INSERT INTO criteria (id, parent_id, subtask_id, kind, text, hash, command)
			VALUES (?, ?, NULL, 'parent_check', ?, ?, ?)`,
			NewID(), parentID, parentCheck, Hash(parentCheck), string(raw)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE parents SET routed = 1, profile = ?, status = 'running', updated_at = ? WHERE id = ?`,
		profile, now, parentID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListSubtasks(parentID string) ([]Subtask, error) {
	rows, err := s.db.Query(`SELECT `+subtaskCols+` FROM subtasks WHERE parent_id = ? ORDER BY created_at`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subtask
	for rows.Next() {
		sub, err := scanSubtask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		phases, err := s.subtaskPhases(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Phases = phases
	}
	return out, nil
}

func (s *Store) ListDependencies(parentID string) ([]Dependency, error) {
	rows, err := s.db.Query(`SELECT d.subtask_id, d.depends_on FROM dependencies d
		JOIN subtasks s ON s.id = d.subtask_id WHERE s.parent_id = ?`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Dependency
	for rows.Next() {
		var d Dependency
		if err := rows.Scan(&d.SubtaskID, &d.DependsOn); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetSubtask(id string) (Subtask, error) {
	row := s.db.QueryRow(`SELECT `+subtaskCols+` FROM subtasks WHERE id = ?`, id)
	sub, err := scanSubtask(row)
	if err != nil {
		return Subtask{}, err
	}
	sub.Phases, err = s.subtaskPhases(sub.ID)
	return sub, err
}

func (s *Store) SubtaskByKey(parentID, key string) (Subtask, error) {
	row := s.db.QueryRow(`SELECT `+subtaskCols+` FROM subtasks WHERE parent_id = ? AND key = ? ORDER BY created_at LIMIT 1`, parentID, key)
	return scanSubtask(row)
}

const runnableSubtask = `s.status IN ('queued', 'running', 'rework') AND s.needs_input = 0 AND s.held = 0
		AND NOT EXISTS (
			SELECT 1 FROM dependencies d
			JOIN subtasks dep ON dep.id = d.depends_on
			WHERE d.subtask_id = s.id AND dep.status != 'complete'
		)`

func (s *Store) NextRunnableSubtask(parentID string) (Subtask, bool, error) {
	row := s.db.QueryRow(`SELECT `+subtaskCols+` FROM subtasks s
		WHERE s.parent_id = ? AND `+runnableSubtask+`
		ORDER BY s.created_at LIMIT 1`, parentID)
	sub, err := scanSubtask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Subtask{}, false, nil
	}
	if err != nil {
		return Subtask{}, false, err
	}
	return sub, true, nil
}

func (s *Store) OpenSubtaskMerge(subtaskID string) (*MergeAttempt, error) {
	row := s.db.QueryRow(`SELECT `+mergeCols+`
		FROM merge_attempts WHERE subtask_id = ? AND status = 'open' ORDER BY created_at LIMIT 1`, subtaskID)
	a, err := scanMerge(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) OpenCorrective(parentID, corrects string) (Subtask, bool, error) {
	row := s.db.QueryRow(`SELECT `+subtaskCols+` FROM subtasks
		WHERE parent_id = ? AND corrective = 1 AND corrects = ? AND status != 'complete'
		ORDER BY created_at LIMIT 1`, parentID, corrects)
	sub, err := scanSubtask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Subtask{}, false, nil
	}
	if err != nil {
		return Subtask{}, false, err
	}
	return sub, true, nil
}

func (s *Store) NextSubtaskMerge() (Subtask, bool, error) {
	if err := s.releaseHeldSubtasks(); err != nil {
		return Subtask{}, false, err
	}
	row := s.db.QueryRow(`SELECT ` + subtaskCols + ` FROM subtasks
		WHERE status = 'merge_pending' AND merge_requested = 1 AND needs_input = 0 AND held = 0
		ORDER BY updated_at LIMIT 1`)
	sub, err := scanSubtask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Subtask{}, false, nil
	}
	if err != nil {
		return Subtask{}, false, err
	}
	return sub, true, nil
}

func (s *Store) SetSubtaskStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE subtasks SET status = ?, merge_requested = CASE WHEN ? = 'merge_pending' THEN merge_requested ELSE 0 END, updated_at = ? WHERE id = ?`,
		status, status, Now(), id)
	return err
}

func (s *Store) SetSubtaskCandidate(id, commit string) error {
	_, err := s.db.Exec(`UPDATE subtasks SET candidate_commit = ?, updated_at = ? WHERE id = ?`, commit, Now(), id)
	return err
}

func (s *Store) SetSubtaskBase(id, commit string) error {
	_, err := s.db.Exec(`UPDATE subtasks SET base_commit = ?, updated_at = ? WHERE id = ? AND base_commit = ''`, commit, Now(), id)
	return err
}

func (s *Store) HoldSubtask(id string) error {
	_, err := s.db.Exec(`UPDATE subtasks SET held = 1, merge_requested = 0, status = 'merge_pending', updated_at = ? WHERE id = ?`, Now(), id)
	return err
}

// releaseHeldSubtasks resumes held merges once every corrective subtask has landed.
func (s *Store) releaseHeldSubtasks() error {
	_, err := s.db.Exec(`UPDATE subtasks AS held_sub SET held = 0, merge_requested = 1, updated_at = ?
		WHERE held = 1
		AND NOT EXISTS (
			SELECT 1 FROM subtasks c WHERE c.parent_id = held_sub.parent_id AND c.corrective = 1 AND c.status != 'complete'
		)`, Now())
	return err
}

func (s *Store) CountCorrective(parentID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM subtasks WHERE parent_id = ? AND corrective = 1`, parentID).Scan(&n)
	return n, err
}

func (s *Store) RemainingRequired(parentID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM subtasks WHERE parent_id = ? AND required = 1 AND status != 'complete'`, parentID).Scan(&n)
	return n, err
}

func (s *Store) InsertSubtask(sub Subtask) error {
	now := Now()
	if sub.ID == "" {
		sub.ID = NewID()
	}
	if sub.CreatedAt == "" {
		sub.CreatedAt = now
	}
	sub.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO subtasks (
		id, parent_id, deliverable, profile, status, candidate_commit, created_at, updated_at,
		key, prompt, harness, model, effort, base_commit, landing_commit, required, corrective, held,
		needs_input, merge_requested, check_text, corrects
	) VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, '', NULL, ?, ?, 0, 0, 0, ?, ?)`,
		sub.ID, sub.ParentID, sub.Deliverable, sub.Profile, sub.Status, sub.CreatedAt, sub.UpdatedAt,
		sub.Key, sub.Prompt, sub.Harness, sub.Model, sub.Effort,
		boolInt(sub.Required), boolInt(sub.Corrective), sub.CheckText, sub.Corrects)
	return err
}

func (s *Store) requestSubtaskMerge(id string) error {
	sub, err := s.GetSubtask(id)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("task %s not found", id)
	}
	if err != nil {
		return err
	}
	if sub.NeedsInput {
		return fmt.Errorf("task %s needs input; retry it", id)
	}
	if sub.Held {
		return fmt.Errorf("task %s is held for a corrective subtask", id)
	}
	if sub.Status != "merge_pending" {
		return fmt.Errorf("task %s is %s", id, sub.Status)
	}
	_, err = s.db.Exec(`UPDATE subtasks SET merge_requested = 1, updated_at = ? WHERE id = ?`, Now(), id)
	return err
}

func (s *Store) RearmSubtaskMerge(id string) error {
	_, err := s.db.Exec(`UPDATE subtasks SET merge_requested = 1, updated_at = ?
		WHERE id = ? AND status = 'merge_pending' AND needs_input = 0 AND held = 0`, Now(), id)
	return err
}

func (s *Store) resolveSubtaskRetry(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM input_requests WHERE subtask_id = ? AND status = 'open'`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("task %s has no open input", id)
	}
	var status, parentID string
	if err := tx.QueryRow(`SELECT status, parent_id FROM subtasks WHERE id = ?`, id).Scan(&status, &parentID); err != nil {
		return err
	}
	now := Now()
	if _, err := tx.Exec(`UPDATE input_requests SET status = 'resolved', response = 'retry', resolved_at = ?
		WHERE subtask_id = ? AND status = 'open'`, now, id); err != nil {
		return err
	}
	mergeRequested := 0
	if status == "merge_pending" {
		mergeRequested = 1
	} else {
		status = "running"
	}
	if _, err := tx.Exec(`UPDATE subtasks SET needs_input = 0, merge_requested = ?, status = ?, updated_at = ? WHERE id = ?`,
		mergeRequested, status, now, id); err != nil {
		return err
	}
	var still int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM subtasks WHERE parent_id = ? AND needs_input = 1`, parentID).Scan(&still); err != nil {
		return err
	}
	if still == 0 {
		if _, err := tx.Exec(`UPDATE parents SET needs_input = 0, updated_at = ? WHERE id = ?`, now, parentID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) OpenSubtaskInput(subID, parentID, phase, transition, summary, evidence string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	var id string
	err = tx.QueryRow(`SELECT id FROM input_requests WHERE subtask_id = ? AND status = 'open' AND blocked_transition = ?`,
		subID, transition).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.Exec(`INSERT INTO input_requests (
			id, parent_id, subtask_id, phase, blocked_transition, summary, evidence, status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), 'open', ?)`,
			NewID(), parentID, subID, phase, transition, summary, evidence, now); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := tx.Exec(`UPDATE input_requests SET phase = ?, summary = ?, evidence = NULLIF(?, '') WHERE id = ?`,
			phase, summary, evidence, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE subtasks SET needs_input = 1, merge_requested = 0, updated_at = ? WHERE id = ?`, now, subID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE parents SET needs_input = 1, updated_at = ? WHERE id = ?`, now, parentID); err != nil {
		return err
	}
	return tx.Commit()
}

// FinalizeSubtask records that the subtask landing is on the branch.
// The parent completes only when every required subtask has landed and a required
// parent check has already passed.
func (s *Store) FinalizeSubtask(attemptID, subtaskID, parentID, landing string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	res, err := tx.Exec(`UPDATE merge_attempts SET status = 'delivered', closed_at = ? WHERE id = ? AND status = 'open'`, now, attemptID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if _, err := tx.Exec(`UPDATE subtasks SET status = 'complete', landing_commit = ?, held = 0, merge_requested = 0, needs_input = 0, updated_at = ? WHERE id = ?`,
		landing, now, subtaskID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM branch_queues WHERE holder_parent_id = ?`, parentID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE input_requests SET status = 'resolved', response = 'delivered', resolved_at = ?
		WHERE subtask_id = ? AND status = 'open'`, now, subtaskID); err != nil {
		return err
	}
	var remaining int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM subtasks WHERE parent_id = ? AND required = 1 AND status != 'complete'`, parentID).Scan(&remaining); err != nil {
		return err
	}
	if remaining == 0 {
		var checks int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM criteria WHERE parent_id = ? AND kind = 'parent_check'`, parentID).Scan(&checks); err != nil {
			return err
		}
		if checks > 0 {
			var passed int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM phase_attempts a JOIN parents p ON p.id = a.parent_id
                WHERE a.parent_id = ? AND a.subtask_id IS NULL AND a.phase = 'parent_check' AND a.commit_id = ?
                AND a.status = CASE WHEN p.mode = 'vibe-max' THEN 'skipped' ELSE 'passed' END`, parentID, landing).Scan(&passed); err != nil {
				return err
			}
			if passed == 0 {
				return tx.Commit()
			}
		}
		if _, err := tx.Exec(`UPDATE parents SET status = 'complete', landing_commit = ?, merge_requested = 0, needs_input = 0, updated_at = ? WHERE id = ?`,
			landing, now, parentID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ParentCheck(parentID string) (Criterion, bool, error) {
	row := s.db.QueryRow(`SELECT id, parent_id, kind, text, hash, IFNULL(command, '') FROM criteria
		WHERE parent_id = ? AND kind = 'parent_check' LIMIT 1`, parentID)
	var c Criterion
	err := row.Scan(&c.ID, &c.ParentID, &c.Kind, &c.Text, &c.Hash, &c.Command)
	if errors.Is(err, sql.ErrNoRows) {
		return Criterion{}, false, nil
	}
	if err != nil {
		return Criterion{}, false, err
	}
	return c, true, nil
}

func (s *Store) BeginPhaseSub(parentID, subtaskID, phase, criteriaHash string) (string, error) {
	id := NewID()
	_, err := s.db.Exec(`INSERT INTO phase_attempts (
		id, parent_id, subtask_id, phase, status, criteria_hash, started_at
	) VALUES (?, ?, ?, ?, 'running', NULLIF(?, ''), ?)`, id, parentID, subtaskID, phase, criteriaHash, Now())
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) PhasePassedSub(subtaskID, phase string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts WHERE subtask_id = ? AND phase = ? AND status = 'passed'`, subtaskID, phase).Scan(&n)
	return n > 0, err
}

func (s *Store) PassedCommitSub(subtaskID, phase string) (string, bool, error) {
	var commit string
	err := s.db.QueryRow(`SELECT commit_id FROM phase_attempts
		WHERE subtask_id = ? AND phase = ? AND status = 'passed' AND commit_id IS NOT NULL
		ORDER BY finished_at DESC LIMIT 1`, subtaskID, phase).Scan(&commit)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return commit, true, nil
}

func (s *Store) FailedCountSub(subtaskID, phase string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts WHERE subtask_id = ? AND phase = ? AND status = 'failed'`, subtaskID, phase).Scan(&n)
	return n, err
}

func (s *Store) HasPassingEvidenceSub(subtaskID, phase, commit, hash string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts
		WHERE subtask_id = ? AND phase = ? AND status = 'passed' AND commit_id = ? AND criteria_hash = ?`,
		subtaskID, phase, commit, hash).Scan(&n)
	return n > 0, err
}

func (s *Store) subtaskPhases(subtaskID string) ([]PhaseAttempt, error) {
	rows, err := s.db.Query(`SELECT id, parent_id, phase, status, IFNULL(criteria_hash, ''), IFNULL(commit_id, ''),
		IFNULL(evidence, ''), tokens, started_at, IFNULL(finished_at, '')
		FROM phase_attempts WHERE subtask_id = ? ORDER BY started_at`, subtaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PhaseAttempt
	for rows.Next() {
		p, err := scanPhase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
