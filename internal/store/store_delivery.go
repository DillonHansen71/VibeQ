package store

func (s *Store) InsertSchedule(sch Schedule) error {
	if sch.ID == "" {
		sch.ID = NewID()
	}
	if sch.CreatedAt == "" {
		sch.CreatedAt = Now()
	}
	if sch.NextRun == "" {
		sch.NextRun = sch.CreatedAt
	}
	if sch.Mode == "" {
		sch.Mode = "vibing"
	}
	if sch.Timezone == "" {
		sch.Timezone = "UTC"
	}
	if sch.MissedRun == "" {
		sch.MissedRun = "skip"
	}
	_, err := s.db.Exec(`INSERT INTO schedules (
		id, name, prompt, target_branch, mode, timezone, missed_run, next_run, active_parent_id, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`,
		sch.ID, sch.Name, sch.Prompt, sch.TargetBranch, sch.Mode, sch.Timezone, sch.MissedRun, sch.NextRun, sch.ActiveParentID, sch.CreatedAt)
	return err
}

func (s *Store) DueSchedules(now string) ([]Schedule, error) {
	rows, err := s.db.Query(`SELECT id, name, prompt, target_branch, mode, timezone, missed_run, next_run,
		IFNULL(active_parent_id, ''), created_at
		FROM schedules
		WHERE next_run <= ?
		AND (
			active_parent_id IS NULL OR active_parent_id = ''
			OR EXISTS (
				SELECT 1 FROM parents p WHERE p.id = active_parent_id AND p.created_at < schedules.next_run
				AND p.status NOT IN ('queued','running','merge_pending')
			)
		)
		ORDER BY next_run LIMIT 1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Schedule
	for rows.Next() {
		var sch Schedule
		if err := rows.Scan(&sch.ID, &sch.Name, &sch.Prompt, &sch.TargetBranch, &sch.Mode, &sch.Timezone, &sch.MissedRun, &sch.NextRun, &sch.ActiveParentID, &sch.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sch)
	}
	return out, rows.Err()
}

func (s *Store) SetScheduleActive(id, parentID string) error {
	_, err := s.db.Exec(`UPDATE schedules SET active_parent_id = ? WHERE id = ?`, parentID, id)
	return err
}

func (s *Store) RecordPR(pr PullRequest) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pull_requests WHERE parent_id = ? AND head_commit = ?`, pr.ParentID, pr.HeadCommit).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if pr.ID == "" {
		pr.ID = NewID()
	}
	if pr.CreatedAt == "" {
		pr.CreatedAt = Now()
	}
	_, err := s.db.Exec(`INSERT INTO pull_requests (
		id, parent_id, remote, base_branch, head_branch, head_commit, commits, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		pr.ID, pr.ParentID, pr.Remote, pr.BaseBranch, pr.HeadBranch, pr.HeadCommit, pr.Commits, pr.CreatedAt)
	return err
}

func (s *Store) ListPRs() ([]PullRequest, error) {
	rows, err := s.db.Query(`SELECT id, parent_id, remote, base_branch, head_branch, head_commit, commits, created_at
		FROM pull_requests ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PullRequest
	for rows.Next() {
		var pr PullRequest
		if err := rows.Scan(&pr.ID, &pr.ParentID, &pr.Remote, &pr.BaseBranch, &pr.HeadBranch, &pr.HeadCommit, &pr.Commits, &pr.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, nil
	}
	return out, nil
}

// ReadyToMerge records verification and the dispatch decision in one transition.
func (s *Store) ReadyToMerge(parent, child string, automatic bool) error {
	if child != "" {
		_, err := s.db.Exec(`UPDATE subtasks SET status='merge_pending',merge_requested=?,updated_at=? WHERE id=? AND parent_id=?`, automatic, Now(), child, parent)
		return err
	}
	_, err := s.db.Exec(`UPDATE parents SET status='merge_pending',merge_requested=?,updated_at=? WHERE id=?`, automatic, Now(), parent)
	return err
}

// ResumeCheckout closes only the observed checkout request; a sibling may be
// waiting for an unrelated decision on the same parent.
func (s *Store) ResumeCheckout(in InputRequest) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	res, err := tx.Exec(`UPDATE input_requests SET status='resolved',response='checkout available',resolved_at=? WHERE id=? AND status='open' AND summary=?`, now, in.ID, in.Summary)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if in.SubtaskID != "" {
		if _, err = tx.Exec(`UPDATE subtasks SET needs_input=0, merge_requested=1,updated_at=?
			WHERE id=? AND status='merge_pending' AND NOT EXISTS (SELECT 1 FROM input_requests WHERE subtask_id=? AND status='open')`, now, in.SubtaskID, in.SubtaskID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE parents SET needs_input=EXISTS(SELECT 1 FROM input_requests WHERE parent_id=? AND status='open'),
		merge_requested=CASE WHEN status='merge_pending' AND ?='' THEN 1 ELSE merge_requested END,updated_at=? WHERE id=?`, in.ParentID, in.SubtaskID, now, in.ParentID); err != nil {
		return err
	}
	return tx.Commit()
}

// LandedRequest supplies intent for the other side of a conflict only when
// this project recorded delivery of exactly that target revision.
func (s *Store) LandedRequest(branch, commit string) (string, error) {
	var prompt string
	err := s.db.QueryRow(`SELECT coalesce((SELECT substr(p.prompt,1,1500)
		FROM merge_attempts a JOIN parents p ON p.id=a.parent_id
		WHERE a.branch=? AND a.landing_commit=? AND a.status='delivered'
		ORDER BY a.closed_at DESC LIMIT 1),'')`, branch, commit).Scan(&prompt)
	return prompt, err
}
