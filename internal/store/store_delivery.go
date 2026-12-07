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
			OR active_parent_id NOT IN (
				SELECT id FROM parents WHERE status IN ('queued', 'running', 'merge_pending')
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
