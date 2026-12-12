package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const TimeLayout = "2006-01-02T15:04:05.000000000Z"

var ErrQueueBusy = errors.New("branch queue is busy")

type Store struct {
	db    *sql.DB
	actor string
}

type Parent struct {
	Priority        string  `json:"priority"`
	BotScope        string  `json:"-"` // Set only during an authenticated connector submission.
	Plan            string  `json:"-"` // Approved instructions loaded by the worker.
	ID              string  `json:"id"`
	Prompt          string  `json:"prompt"`
	Requester       string  `json:"requester,omitempty"`
	FollowUp        string  `json:"follow_up_to,omitempty"`
	Delivery        string  `json:"delivery,omitempty"`
	Project         string  `json:"github_project,omitempty"`
	Mode            string  `json:"mode"`
	TargetBranch    string  `json:"target_branch"`
	Status          string  `json:"status"`
	Profile         string  `json:"profile"`
	BaseCommit      string  `json:"base_commit"`
	CandidateCommit string  `json:"candidate_commit,omitempty"`
	LandingCommit   string  `json:"landing_commit,omitempty"`
	NeedsInput      bool    `json:"needs_input"`
	MergeRequested  bool    `json:"merge_requested"`
	Routed          bool    `json:"routed"`
	ConfigSnapshot  string  `json:"-"`
	SubmittedCheck  *string `json:"submitted_check,omitempty"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
}

// Subtask is one deliverable of a parent. A childless parent has none.
type Subtask struct {
	ID              string         `json:"id"`
	ParentID        string         `json:"parent_id"`
	Key             string         `json:"key"`
	Deliverable     string         `json:"deliverable"`
	Prompt          string         `json:"prompt"`
	Profile         string         `json:"profile"`
	Harness         string         `json:"harness"`
	Model           string         `json:"model"`
	Effort          string         `json:"effort"`
	Status          string         `json:"status"`
	BaseCommit      string         `json:"base_commit,omitempty"`
	CandidateCommit string         `json:"candidate_commit,omitempty"`
	LandingCommit   string         `json:"landing_commit,omitempty"`
	CheckText       string         `json:"check_text,omitempty"`
	Corrects        string         `json:"corrects,omitempty"`
	Required        bool           `json:"required"`
	Corrective      bool           `json:"corrective"`
	Held            bool           `json:"held"`
	NeedsInput      bool           `json:"needs_input"`
	MergeRequested  bool           `json:"merge_requested"`
	DependsOn       []string       `json:"depends_on,omitempty"`
	CreatedAt       string         `json:"created_at"`
	UpdatedAt       string         `json:"updated_at"`
	Phases          []PhaseAttempt `json:"phases,omitempty"`
}

type Dependency struct {
	SubtaskID string `json:"subtask_id"`
	DependsOn string `json:"depends_on"`
}

type Criterion struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Hash     string `json:"hash"`
	Command  string `json:"command,omitempty"`
}

type PhaseAttempt struct {
	SubtaskID    string `json:"-"`
	ID           string `json:"id"`
	ParentID     string `json:"parent_id"`
	Phase        string `json:"phase"`
	Status       string `json:"status"`
	CriteriaHash string `json:"criteria_hash,omitempty"`
	CommitID     string `json:"commit_id,omitempty"`
	Evidence     string `json:"evidence,omitempty"`
	Tokens       *int   `json:"tokens,omitempty"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at,omitempty"`
}

type InputRequest struct {
	// FixNotice is a live check of the target branch. It is not part
	// of the saved conversation or the ID of the displayed proposal.
	FixNotice         string        `json:"-"`
	Conflict          *ConflictInfo `json:"conflict,omitempty"`
	Discussion        []Turn        `json:"discussion,omitempty"`
	SubtaskID         string        `json:"subtask_id,omitempty"`
	ID                string        `json:"id"`
	ParentID          string        `json:"parent_id"`
	Phase             string        `json:"phase"`
	BlockedTransition string        `json:"blocked_transition"`
	Summary           string        `json:"summary"`
	Evidence          string        `json:"evidence,omitempty"`
	Status            string        `json:"status"`
	Response          string        `json:"response,omitempty"`
	CreatedAt         string        `json:"created_at"`
	ResolvedAt        string        `json:"resolved_at,omitempty"`
}

type MergeAttempt struct {
	ID             string `json:"id"`
	ParentID       string `json:"parent_id"`
	SubtaskID      string `json:"subtask_id,omitempty"`
	Branch         string `json:"branch"`
	ExpectedCommit string `json:"expected_commit"`
	LandingCommit  string `json:"landing_commit"`
	Status         string `json:"status"`
	CreatedAt      string `json:"created_at"`
	ClosedAt       string `json:"closed_at,omitempty"`
}

type Task struct {
	Call                *AssistantCall `json:"assistant_call,omitempty"`
	Batch               *BatchPosition `json:"batch,omitempty"`
	Related             []TaskLink     `json:"related,omitempty"`
	Prerequisites       []Prerequisite `json:"prerequisites,omitempty"`
	Revising            bool           `json:"revising,omitempty"`
	WaitingForAssistant bool           `json:"-"`
	Reviews             []ReviewLink   `json:"reviews,omitempty"`
	Publications        []Publication  `json:"publications,omitempty"`
	Parent
	ModelTokens  map[string]int64 `json:"model_tokens,omitempty"`
	Phases       []PhaseAttempt   `json:"phases"`
	Criteria     []Criterion      `json:"criteria"`
	Subtasks     []Subtask        `json:"subtasks,omitempty"`
	Dependencies []Dependency     `json:"dependencies,omitempty"`
}

type Schedule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Prompt         string `json:"prompt"`
	TargetBranch   string `json:"target_branch"`
	Mode           string `json:"mode"`
	Timezone       string `json:"timezone"`
	MissedRun      string `json:"missed_run"`
	NextRun        string `json:"next_run"`
	ActiveParentID string `json:"active_parent_id,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type PullRequest struct {
	ID         string `json:"id"`
	ParentID   string `json:"parent_id"`
	Remote     string `json:"remote"`
	BaseBranch string `json:"base_branch"`
	HeadBranch string `json:"head_branch"`
	HeadCommit string `json:"head_commit"`
	Commits    string `json:"commits"`
	CreatedAt  string `json:"created_at"`
}

type Snapshot struct {
	Tasks  []Task         `json:"tasks"`
	Inputs []InputRequest `json:"inputs"`
	Merges []MergeAttempt `json:"merges"`
	PRs    []PullRequest  `json:"prs,omitempty"`
}

func (s *Store) InsertParent(p Parent) error {
	_, err := s.SubmitParent(p, "", "")
	return err
}

// RequestID returns the original task even if its prompt has since been
// revised or its branch has been deleted. The original request is immutable.
func (s *Store) RequestID(requester, key, hash string) (string, error) {
	var id, existing string
	err := s.db.QueryRow(`SELECT id, request_hash FROM parents WHERE requester=? AND request_key=?`, requester, key).Scan(&id, &existing)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if existing != hash {
		return "", fmt.Errorf("request ID already used for a different submission by %s", requester)
	}
	return id, nil
}

// SubmitParent atomically claims a sender's request key. NULL keys let
// ordinary submissions repeat the same prompt intentionally.
func (s *Store) SubmitParent(p Parent, key, hash string, after ...string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	inserted, err := insertParent(tx, p, key, hash)
	if err != nil {
		return "", err
	}
	if !inserted {
		if err := tx.Rollback(); err != nil {
			return "", err
		}
		return s.RequestID(p.Requester, key, hash)
	}
	if err := linkTasks(tx, p.ID, after); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return p.ID, nil
}

func insertParent(tx *sql.Tx, p Parent, key, hash string) (bool, error) {
	priority, err := Priority(p.Priority)
	if err != nil {
		return false, err
	}
	now := Now()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	if p.UpdatedAt == "" {
		p.UpdatedAt = now
	}
	res, err := tx.Exec(`
		INSERT INTO parents (
			id, prompt, mode, target_branch, status, profile, base_commit,
			candidate_commit, landing_commit, needs_input, merge_requested,
			config_snapshot, created_at, updated_at, submitted_check, requester, request_key, request_hash, delivery, github_project,follow_up_to,priority
		) VALUES (?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, COALESCE(?, ''), ?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''),?)
		ON CONFLICT(requester,request_key) DO NOTHING`,
		p.ID, p.Prompt, p.Mode, p.TargetBranch, p.Status, p.Profile, p.BaseCommit,
		p.CandidateCommit, p.LandingCommit, boolInt(p.NeedsInput), boolInt(p.MergeRequested),
		p.ConfigSnapshot, p.CreatedAt, p.UpdatedAt, p.SubmittedCheck, p.Requester, key, hash, p.Delivery, p.Project, p.FollowUp, priority,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	if p.BotScope != "" {
		if _, err := tx.Exec("INSERT INTO task_delegations(parent_id,scope) VALUES(?,?)", p.ID, p.BotScope); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *Store) GetParent(id string) (Parent, error) {
	row := s.db.QueryRow(`SELECT `+parentCols+` FROM parents WHERE id = ?`, id)
	return scanParent(row)
}

func (s *Store) ListParents() ([]Parent, error) {
	rows, err := s.db.Query(`SELECT ` + parentCols + ` FROM parents ORDER BY target_branch, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Parent
	for rows.Next() {
		p, err := scanParent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) NextActionable(busy []string) (Parent, bool, error) {
	row := s.db.QueryRow(`SELECT `+parentCols+` FROM parents p
		WHERE p.id NOT IN (SELECT value FROM json_each(?)) AND p.status IN ('queued', 'running') AND `+prerequisitesReady+`
		AND NOT EXISTS (SELECT 1 FROM input_requests i WHERE i.parent_id = p.id AND i.subtask_id IS NULL AND i.status = 'open') AND (
			(p.needs_input = 0 AND NOT EXISTS (SELECT 1 FROM subtasks WHERE parent_id = p.id))
			OR EXISTS (SELECT 1 FROM subtasks s WHERE s.parent_id = p.id AND `+runnableSubtask+`)
		)
		ORDER BY CASE priority WHEN 'high' THEN 0 WHEN 'low' THEN 2 ELSE 1 END, created_at, id LIMIT 1`, busyParents(busy))
	p, err := scanParent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Parent{}, false, nil
	}
	if err != nil {
		return Parent{}, false, err
	}
	return p, true, nil
}

func (s *Store) SetStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE parents SET status = ?, updated_at = ? WHERE id = ?`, status, Now(), id)
	return err
}

func (s *Store) SetCandidate(id, commit string) error {
	_, err := s.db.Exec(`UPDATE parents SET candidate_commit = ?, updated_at = ? WHERE id = ?`, commit, Now(), id)
	return err
}

// RearmMerge asks the worker to retry a merge that is still pending and not blocked.
func (s *Store) RearmMerge(id string) error {
	_, err := s.db.Exec(`UPDATE parents SET merge_requested = 1, updated_at = ?
		WHERE id = ? AND status = 'merge_pending' AND needs_input = 0`, Now(), id)
	return err
}

func (s *Store) RequestMerge(id string) error {
	p, err := s.GetParent(id)
	if err == nil {
		if p.NeedsInput {
			return fmt.Errorf("task %s needs input; retry it", id)
		}
		if p.Status != "merge_pending" {
			return fmt.Errorf("task %s is %s", id, p.Status)
		}
		if p.MergeRequested {
			return nil
		}
		return s.ApproveMerge(Decision{Kind: "merge", ParentID: p.ID, Candidate: p.CandidateCommit, WaitingFrom: p.UpdatedAt})
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.requestSubtaskMerge(id)
}

// ResolveRetry closes open input and lets the worker resume the blocked transition.
func (s *Store) ResolveRetry(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE input_requests SET blocked_transition='rework_plan',status='planning',response='retry planning' WHERE (parent_id=? OR subtask_id=?) AND blocked_transition='repair_error' AND status='open'`, id, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		return tx.Commit()
	}
	var awaitingPlan bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM input_requests WHERE (parent_id=? OR subtask_id=?) AND (phase='plan' OR blocked_transition IN ('rework_plan','conflict_fix','local_revision')) AND status IN ('planning','approved','open'))`, id, id).Scan(&awaitingPlan); err != nil {
		return err
	}
	if awaitingPlan {
		return fmt.Errorf("review the proposed plan, then approve it or request a revision")
	}
	var child bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM subtasks WHERE id=?)`, id).Scan(&child); err != nil {
		return err
	}
	if child {
		return resolveSubtaskRetry(tx, id)
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM input_requests WHERE parent_id = ? AND status = 'open'`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("task %s has no open input", id)
	}
	// Status prints the parent id when a child needs input. Resuming that parent
	// must resume those children too. Closing only the input row leaves the child
	// at needs_input with nothing for a later retry to find.
	rows, err := tx.Query(`SELECT id, status FROM subtasks WHERE parent_id = ? AND needs_input = 1`, id)
	if err != nil {
		return err
	}
	type blockedChild struct{ id, status string }
	var children []blockedChild
	for rows.Next() {
		var child blockedChild
		if err := rows.Scan(&child.id, &child.status); err != nil {
			rows.Close()
			return err
		}
		children = append(children, child)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var status string
	if err := tx.QueryRow(`SELECT status FROM parents WHERE id = ?`, id).Scan(&status); err != nil {
		return err
	}
	now := Now()
	for _, child := range children {
		mergeRequested := 0
		childStatus := child.status
		if childStatus == "merge_pending" {
			mergeRequested = 1
		} else {
			childStatus = "running"
		}
		if _, err := tx.Exec(`UPDATE subtasks SET needs_input = 0, merge_requested = ?, status = ?, updated_at = ? WHERE id = ?`,
			mergeRequested, childStatus, now, child.id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE input_requests SET status = 'resolved', response = 'retry', resolved_at = ?
		WHERE parent_id = ? AND status = 'open'`, now, id); err != nil {
		return err
	}
	mergeRequested := 0
	if status == "merge_pending" {
		mergeRequested = 1
	} else if status != "complete" {
		status = "running"
	}
	if _, err := tx.Exec(`UPDATE parents SET needs_input = 0, merge_requested = ?, status = ?, updated_at = ? WHERE id = ?`,
		mergeRequested, status, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) InsertCriterion(c Criterion) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM criteria WHERE parent_id = ? AND kind = ?`, c.ParentID, c.Kind).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO criteria (id, parent_id, subtask_id, kind, text, hash, command)
		VALUES (?, ?, NULL, ?, ?, ?, NULLIF(?, ''))`, c.ID, c.ParentID, c.Kind, c.Text, c.Hash, c.Command)
	return err
}

func (s *Store) Criteria(parentID string) ([]Criterion, error) {
	rows, err := s.db.Query(`SELECT id, parent_id, kind, text, hash, IFNULL(command, '') FROM criteria WHERE parent_id = ? ORDER BY kind`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Criterion
	for rows.Next() {
		var c Criterion
		if err := rows.Scan(&c.ID, &c.ParentID, &c.Kind, &c.Text, &c.Hash, &c.Command); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) BeginPhase(parentID, phase, criteriaHash string) (string, error) {
	id := NewID()
	_, err := s.db.Exec(`INSERT INTO phase_attempts (
		id, parent_id, subtask_id, phase, status, criteria_hash, started_at
	) VALUES (?, ?, NULL, ?, 'running', NULLIF(?, ''), ?)`, id, parentID, phase, criteriaHash, Now())
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) FinishPhase(id, status, commitID, evidence, criteriaHash string, tokens *int) error {
	var tok any
	if tokens != nil {
		tok = *tokens
	}
	_, err := s.db.Exec(`UPDATE phase_attempts SET status = ?, commit_id = NULLIF(?, ''), evidence = NULLIF(?, ''),
		criteria_hash = COALESCE(NULLIF(?, ''), criteria_hash), tokens = ?, finished_at = ? WHERE id = ?`,
		status, commitID, evidence, criteriaHash, tok, Now(), id)
	return err
}

func (s *Store) RecordPhaseSub(subtaskID string, p PhaseAttempt) error {
	now := Now()
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.StartedAt == "" {
		p.StartedAt = now
	}
	if p.FinishedAt == "" {
		p.FinishedAt = now
	}
	var tok any
	if p.Tokens != nil {
		tok = *p.Tokens
	}
	_, err := s.db.Exec(`INSERT INTO phase_attempts (
		id, parent_id, subtask_id, phase, status, criteria_hash, commit_id, evidence, tokens, started_at, finished_at
	) VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?)`,
		p.ID, p.ParentID, subtaskID, p.Phase, p.Status, p.CriteriaHash, p.CommitID, p.Evidence, tok, p.StartedAt, p.FinishedAt)
	return err
}

func (s *Store) RecordPhase(p PhaseAttempt) error {
	now := Now()
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.StartedAt == "" {
		p.StartedAt = now
	}
	if p.FinishedAt == "" {
		p.FinishedAt = now
	}
	var tok any
	if p.Tokens != nil {
		tok = *p.Tokens
	}
	_, err := s.db.Exec(`INSERT INTO phase_attempts (
		id, parent_id, subtask_id, phase, status, criteria_hash, commit_id, evidence, tokens, started_at, finished_at
	) VALUES (?, ?, NULL, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?)`,
		p.ID, p.ParentID, p.Phase, p.Status, p.CriteriaHash, p.CommitID, p.Evidence, tok, p.StartedAt, p.FinishedAt)
	return err
}

func (s *Store) PhasePassed(parentID, phase string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts WHERE parent_id = ? AND subtask_id IS NULL AND phase = ? AND status = 'passed'`, parentID, phase).Scan(&n)
	return n > 0, err
}

func (s *Store) PassedCommit(parentID, phase string) (string, bool, error) {
	var commit string
	err := s.db.QueryRow(`SELECT commit_id FROM phase_attempts
		WHERE parent_id = ? AND subtask_id IS NULL AND phase = ? AND status = 'passed' AND commit_id IS NOT NULL
		ORDER BY finished_at DESC LIMIT 1`, parentID, phase).Scan(&commit)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return commit, true, nil
}

func (s *Store) FailedCount(parentID, phase string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts WHERE parent_id = ? AND subtask_id IS NULL AND phase = ? AND status = 'failed'`, parentID, phase).Scan(&n)
	return n, err
}

func (s *Store) HasPassingEvidence(parentID, phase, commit, hash string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM phase_attempts
		WHERE parent_id = ? AND subtask_id IS NULL AND phase = ? AND status = 'passed' AND commit_id = ? AND criteria_hash = ?`,
		parentID, phase, commit, hash).Scan(&n)
	return n > 0, err
}

func (s *Store) Phases(parentID string) ([]PhaseAttempt, error) {
	rows, err := s.db.Query(`SELECT `+phaseCols+` FROM phase_attempts WHERE parent_id = ? AND subtask_id IS NULL ORDER BY started_at`, parentID)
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

func (s *Store) OpenInput(in InputRequest) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	var id string
	err = tx.QueryRow(`SELECT id FROM input_requests WHERE parent_id = ? AND subtask_id IS NULL AND status = 'open' AND blocked_transition = ?`,
		in.ParentID, in.BlockedTransition).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if in.ID == "" {
			in.ID = NewID()
		}
		if _, err := tx.Exec(`INSERT INTO input_requests (
			id, parent_id, subtask_id, phase, blocked_transition, summary, evidence, status, created_at
		) VALUES (?, ?, NULL, ?, ?, ?, NULLIF(?, ''), 'open', ?)`,
			in.ID, in.ParentID, in.Phase, in.BlockedTransition, in.Summary, in.Evidence, now); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		if _, err := tx.Exec(`UPDATE input_requests SET phase = ?, summary = ?, evidence = NULLIF(?, '') WHERE id = ?`,
			in.Phase, in.Summary, in.Evidence, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE parents SET needs_input = 1, merge_requested = 0, updated_at = ? WHERE id = ?`, now, in.ParentID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListOpenInputs() ([]InputRequest, error) {
	return s.listInputs(false, "")
}

func (s *Store) listInputs(includeProcessing bool, subset string) ([]InputRequest, error) {
	query := `SELECT ` + inputCols + ` FROM input_requests WHERE (status='open' OR (? AND status IN ('planning','approved')))`
	args := []any{includeProcessing}
	if subset != "" {
		query += " AND parent_id IN (SELECT value FROM json_each(?))"
		args = append(args, subset)
	}
	rows, err := s.db.Query(query+" ORDER BY created_at", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InputRequest
	for rows.Next() {
		in, err := scanInput(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) CreateMergeAttempt(a MergeAttempt) error {
	if a.CreatedAt == "" {
		a.CreatedAt = Now()
	}
	_, err := s.db.Exec(`INSERT INTO merge_attempts (
		id, parent_id, subtask_id, branch, expected_commit, landing_commit, status, created_at
	) VALUES (?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)`,
		a.ID, a.ParentID, a.SubtaskID, a.Branch, a.ExpectedCommit, a.LandingCommit, a.Status, a.CreatedAt)
	return err
}

func (s *Store) OpenMergeAttempt(parentID string) (*MergeAttempt, error) {
	row := s.db.QueryRow(`SELECT `+mergeCols+`
		FROM merge_attempts WHERE parent_id = ? AND subtask_id IS NULL AND status = 'open' ORDER BY created_at LIMIT 1`, parentID)
	a, err := scanMerge(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) OpenMergeAttempts() ([]MergeAttempt, error) {
	rows, err := s.db.Query(`SELECT ` + mergeCols + `
		FROM merge_attempts WHERE status = 'open' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MergeAttempt
	for rows.Next() {
		a, err := scanMerge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListMergeAttempts() ([]MergeAttempt, error) {
	return s.mergeAttempts("")
}
func (s *Store) mergeAttempts(parent string) ([]MergeAttempt, error) {
	rows, err := s.db.Query(`SELECT `+mergeCols+` FROM merge_attempts WHERE ?='' OR parent_id=? ORDER BY created_at`, parent, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MergeAttempt
	for rows.Next() {
		a, err := scanMerge(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FinalizeDelivery records that the landing commit is on the branch.
// It commits the attempt, the parent, and the queue release together.
// A second call is a no-op once the attempt is no longer open.
func (s *Store) FinalizeDelivery(attemptID, parentID, landing string) error {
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
	if _, err := tx.Exec(`UPDATE parents SET status = 'complete', landing_commit = ?, merge_requested = 0, needs_input = 0, updated_at = ? WHERE id = ?`,
		landing, now, parentID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM branch_queues WHERE holder_parent_id = ?`, parentID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE input_requests SET status = 'resolved', response = 'delivered', resolved_at = ?
		WHERE parent_id = ? AND status = 'open'`, now, parentID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MarkRebuild(id, branch string) error {
	return s.closeAttempt(id, branch, "rebuild")
}

func (s *Store) MarkAmbiguous(id, branch string) error {
	return s.closeAttempt(id, branch, "ambiguous")
}

func (s *Store) closeAttempt(id, branch, status string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	if _, err := tx.Exec(`UPDATE merge_attempts SET status = ?, closed_at = ? WHERE id = ? AND status = 'open'`, status, now, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM branch_queues WHERE branch = ?`, branch); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AcquireQueue(branch, parentID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var holder string
	err = tx.QueryRow(`SELECT holder_parent_id FROM branch_queues WHERE branch = ?`, branch).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := tx.Exec(`INSERT INTO branch_queues (branch, holder_parent_id, acquired_at) VALUES (?, ?, ?)`, branch, parentID, Now()); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if holder == parentID {
		return tx.Commit()
	}
	return ErrQueueBusy
}

func (s *Store) ReleaseQueue(branch, parentID string) error {
	_, err := s.db.Exec(`DELETE FROM branch_queues WHERE branch = ? AND holder_parent_id = ?`, branch, parentID)
	return err
}

func (s *Store) ReleaseOrphanQueues() error {
	_, err := s.db.Exec(`DELETE FROM branch_queues
		WHERE branch NOT IN (SELECT branch FROM merge_attempts WHERE status = 'open')`)
	return err
}

func (s *Store) InterruptRunningPhases() error {
	// A restarted worker owns the project lock. Its predecessor cannot
	// finish or release any leftover calls.
	if _, err := s.db.Exec("DELETE FROM assistant_calls"); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE phase_attempts SET status = 'interrupted', finished_at = ? WHERE status = 'running'`, Now())
	return err
}

func (s *Store) Snapshot() (Snapshot, error) {
	parents, err := s.ListParents()
	if err != nil {
		return Snapshot{}, err
	}
	snap, err := s.snapshotTasks(parents, false)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Merges, err = s.ListMergeAttempts()
	if err != nil {
		return Snapshot{}, err
	}
	snap.PRs, err = s.ListPRs()
	if err != nil {
		return Snapshot{}, err
	}
	if snap.Tasks == nil {
		snap.Tasks = []Task{}
	}
	if snap.Inputs == nil {
		snap.Inputs = []InputRequest{}
	}
	if snap.Merges == nil {
		snap.Merges = []MergeAttempt{}
	}
	return snap, nil
}

// TaskSnapshot reads just one task and its pending decisions for local
// integrations. Do not poll every other task's phase logs while waiting.
func (s *Store) TaskSnapshot(id string) (Snapshot, error) {
	p, err := s.GetParent(id)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, fmt.Errorf("task %s not found", id)
	}
	if err != nil {
		return Snapshot{}, err
	}
	snap, err := s.snapshotTasks([]Parent{p}, false)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Merges, err = s.mergeAttempts(id)
	return snap, err
}

func (s *Store) snapshotTasks(parents []Parent, cardsOnly bool) (Snapshot, error) {
	var subset string
	if cardsOnly || len(parents) == 1 {
		ids := make([]string, len(parents))
		for i := range parents {
			ids[i] = parents[i].ID
		}
		subset = busyParents(ids)
	}
	tasks, err := s.loadTasks(parents, subset, cardsOnly)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Tasks: tasks}
	var only string
	if len(parents) == 1 {
		only = parents[0].ID
	}
	calls, err := s.ActiveCalls(only)
	if err != nil {
		return Snapshot{}, err
	}
	byTask := make(map[string]*AssistantCall, len(calls))
	for i := range calls {
		byTask[calls[i].Task] = &calls[i]
	}
	snap.Inputs, err = s.listInputs(true, subset)
	if err != nil {
		return Snapshot{}, err
	}
	// A repair being planned or applied is worker activity. Present an input
	// badge only for an outstanding human decision, including on routed tasks.
	open, processing, actionable := map[string]bool{}, map[string]bool{}, map[string]bool{}
	revising := map[string]bool{}
	for _, in := range snap.Inputs {
		if in.BlockedTransition == "local_revision" && in.Status == "approved" {
			revising[in.ParentID] = true
		}
		owners := processing
		if in.Status == "open" {
			owners = open
			if in.AwaitingReply() {
				actionable[in.ParentID] = true
			}
		}
		owners[in.ParentID], owners[in.SubtaskID] = true, true
	}
	for i := range snap.Tasks {
		task := &snap.Tasks[i]
		task.Call = byTask[task.ID]
		task.Revising = revising[task.ID]
		task.WaitingForAssistant = open[task.ID] && !actionable[task.ID]
		if processing[task.ID] && !open[task.ID] {
			task.Status, task.NeedsInput = "running", false
		}
		for j := range task.Subtasks {
			sub := &task.Subtasks[j]
			if processing[sub.ID] && !open[sub.ID] {
				sub.Status, sub.NeedsInput = "running", false
			}
		}
	}
	return snap, nil
}

func NewID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000")))[:12]
	}
	return hex.EncodeToString(b)
}

func Hash(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

func Now() string { return time.Now().UTC().Format(TimeLayout) }

type scanner interface {
	Scan(dest ...any) error
}

const parentCols = `id, prompt, mode, target_branch, status, profile, base_commit,
	IFNULL(candidate_commit, ''), IFNULL(landing_commit, ''), needs_input, merge_requested,
	config_snapshot, created_at, updated_at, routed, submitted_check, requester, delivery, github_project,IFNULL(follow_up_to,''),priority`

const mergeCols = `id, parent_id, IFNULL(subtask_id, ''), branch, expected_commit, landing_commit, status, created_at, IFNULL(closed_at, '')`

func scanParent(row scanner) (Parent, error) {
	var p Parent
	var needs, merge, routed int
	err := row.Scan(&p.ID, &p.Prompt, &p.Mode, &p.TargetBranch, &p.Status, &p.Profile, &p.BaseCommit,
		&p.CandidateCommit, &p.LandingCommit, &needs, &merge, &p.ConfigSnapshot, &p.CreatedAt, &p.UpdatedAt, &routed, &p.SubmittedCheck, &p.Requester, &p.Delivery, &p.Project, &p.FollowUp, &p.Priority)
	p.NeedsInput = needs != 0
	p.MergeRequested = merge != 0
	p.Routed = routed != 0
	return p, err
}

func scanPhase(row scanner) (PhaseAttempt, error) {
	var p PhaseAttempt
	var tok sql.NullInt64
	err := row.Scan(&p.ID, &p.ParentID, &p.SubtaskID, &p.Phase, &p.Status, &p.CriteriaHash, &p.CommitID, &p.Evidence, &tok, &p.StartedAt, &p.FinishedAt)
	if tok.Valid {
		n := int(tok.Int64)
		p.Tokens = &n
	}
	return p, err
}

func scanInput(row scanner) (InputRequest, error) {
	var in InputRequest
	var discussion, conflict string
	err := row.Scan(&in.ID, &in.ParentID, &in.SubtaskID, &in.Phase, &in.BlockedTransition, &in.Summary, &in.Evidence, &in.Status, &in.Response, &in.CreatedAt, &in.ResolvedAt, &discussion, &conflict)
	if err == nil {
		err = json.Unmarshal([]byte(discussion), &in.Discussion)
	}
	if err == nil && conflict != "" {
		err = json.Unmarshal([]byte(conflict), &in.Conflict)
	}
	return in, err
}

func scanMerge(row scanner) (MergeAttempt, error) {
	var a MergeAttempt
	err := row.Scan(&a.ID, &a.ParentID, &a.SubtaskID, &a.Branch, &a.ExpectedCommit, &a.LandingCommit, &a.Status, &a.CreatedAt, &a.ClosedAt)
	return a, err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

const schema = `
CREATE TABLE IF NOT EXISTS parents (
  id TEXT PRIMARY KEY,
  prompt TEXT NOT NULL,
  mode TEXT NOT NULL,
  target_branch TEXT NOT NULL,
  status TEXT NOT NULL,
  profile TEXT NOT NULL,
  base_commit TEXT NOT NULL,
  candidate_commit TEXT,
  landing_commit TEXT,
  needs_input INTEGER NOT NULL DEFAULT 0,
  merge_requested INTEGER NOT NULL DEFAULT 0,
  config_snapshot TEXT NOT NULL,
  submitted_check TEXT,
  requester TEXT NOT NULL DEFAULT '',
  request_key TEXT,
  request_hash TEXT NOT NULL DEFAULT '',
  delivery TEXT NOT NULL DEFAULT '',
  github_project TEXT NOT NULL DEFAULT '',
  follow_up_to TEXT REFERENCES parents(id),
  priority TEXT NOT NULL DEFAULT 'normal',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  routed INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS assistant_calls (
  parent_id TEXT PRIMARY KEY REFERENCES parents(id) ON DELETE CASCADE,
  assistant TEXT NOT NULL,
  step TEXT NOT NULL,
  queued_at TEXT NOT NULL,
  started_at TEXT NOT NULL,
  minutes INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS task_dependencies (
  parent_id TEXT NOT NULL REFERENCES parents(id),
  required_id TEXT NOT NULL REFERENCES parents(id),
  PRIMARY KEY(parent_id,required_id),
  CHECK(parent_id<>required_id)
);
CREATE INDEX IF NOT EXISTS task_dependents ON task_dependencies(required_id,parent_id);

CREATE TABLE IF NOT EXISTS task_batches (
  parent_id TEXT PRIMARY KEY REFERENCES parents(id),
  batch_id TEXT NOT NULL,
  position INTEGER NOT NULL CHECK(position > 0),
  size INTEGER NOT NULL CHECK(position <= size),
  success TEXT NOT NULL DEFAULT '',
  UNIQUE(batch_id,position)
);

CREATE TABLE IF NOT EXISTS task_delegations (
  parent_id TEXT PRIMARY KEY REFERENCES parents(id),
  scope TEXT NOT NULL CHECK(length(scope)=64)
);
CREATE INDEX IF NOT EXISTS delegation_scope ON task_delegations(scope,parent_id);

CREATE TABLE IF NOT EXISTS subtasks (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  deliverable TEXT NOT NULL,
  profile TEXT NOT NULL,
  status TEXT NOT NULL,
  candidate_commit TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  key TEXT NOT NULL DEFAULT '',
  prompt TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  effort TEXT NOT NULL DEFAULT '',
  base_commit TEXT NOT NULL DEFAULT '',
  landing_commit TEXT,
  required INTEGER NOT NULL DEFAULT 1,
  corrective INTEGER NOT NULL DEFAULT 0,
  held INTEGER NOT NULL DEFAULT 0,
  needs_input INTEGER NOT NULL DEFAULT 0,
  merge_requested INTEGER NOT NULL DEFAULT 0,
  check_text TEXT NOT NULL DEFAULT '',
  corrects TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS dependencies (
  subtask_id TEXT NOT NULL REFERENCES subtasks(id),
  depends_on TEXT NOT NULL REFERENCES subtasks(id),
  PRIMARY KEY (subtask_id, depends_on)
);

CREATE TABLE IF NOT EXISTS criteria (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  subtask_id TEXT REFERENCES subtasks(id),
  kind TEXT NOT NULL,
  text TEXT NOT NULL,
  hash TEXT NOT NULL,
  command TEXT
);

CREATE TABLE IF NOT EXISTS task_model_tokens (
  parent_id TEXT NOT NULL REFERENCES parents(id),
  model TEXT NOT NULL,
  tokens INTEGER NOT NULL,
  PRIMARY KEY (parent_id, model)
);

CREATE TABLE IF NOT EXISTS phase_attempts (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  subtask_id TEXT REFERENCES subtasks(id),
  phase TEXT NOT NULL,
  status TEXT NOT NULL,
  criteria_hash TEXT,
  commit_id TEXT,
  evidence TEXT,
  tokens INTEGER,
  started_at TEXT NOT NULL,
  finished_at TEXT
);

CREATE INDEX IF NOT EXISTS task_phase_order ON phase_attempts(parent_id, subtask_id, started_at);
CREATE INDEX IF NOT EXISTS task_subtasks ON subtasks(parent_id, created_at);
CREATE INDEX IF NOT EXISTS task_criteria ON criteria(parent_id,kind);

CREATE TABLE IF NOT EXISTS input_requests (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  subtask_id TEXT REFERENCES subtasks(id),
  phase TEXT NOT NULL,
  blocked_transition TEXT NOT NULL,
  summary TEXT NOT NULL,
  evidence TEXT,
  status TEXT NOT NULL,
  response TEXT,
  created_at TEXT NOT NULL,
  resolved_at TEXT
);

CREATE TABLE IF NOT EXISTS merge_attempts (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  subtask_id TEXT REFERENCES subtasks(id),
  branch TEXT NOT NULL,
  expected_commit TEXT NOT NULL,
  landing_commit TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  closed_at TEXT
);

CREATE TABLE IF NOT EXISTS branch_queues (
  branch TEXT PRIMARY KEY,
  holder_parent_id TEXT NOT NULL,
  acquired_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS schedules (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  prompt TEXT NOT NULL,
  target_branch TEXT NOT NULL,
  mode TEXT NOT NULL,
  timezone TEXT NOT NULL,
  missed_run TEXT NOT NULL,
  next_run TEXT NOT NULL,
  active_parent_id TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS review_links (
  parent_id TEXT NOT NULL REFERENCES parents(id),
  url TEXT NOT NULL,
  state TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  github TEXT NOT NULL DEFAULT '',
  synced_at TEXT NOT NULL DEFAULT '',
  sync_error TEXT NOT NULL DEFAULT '',
  managed_id TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (parent_id, url)
);

CREATE TABLE IF NOT EXISTS publications (
  work_id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  title TEXT NOT NULL,
  base_commit TEXT NOT NULL,
  candidate TEXT NOT NULL,
  published_commit TEXT NOT NULL DEFAULT '',
  merge_commit TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL,
  failure TEXT NOT NULL DEFAULT '',
  revision TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  next_check TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS publication_tasks ON publications(parent_id, updated_at);
CREATE INDEX IF NOT EXISTS publication_checks ON publications(state, next_check);

CREATE TABLE IF NOT EXISTS pull_requests (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL REFERENCES parents(id),
  remote TEXT NOT NULL,
  base_branch TEXT NOT NULL,
  head_branch TEXT NOT NULL,
  head_commit TEXT NOT NULL,
  commits TEXT NOT NULL,
  created_at TEXT NOT NULL
);
`

var alters = []string{
	`ALTER TABLE task_batches ADD COLUMN success TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE parents ADD COLUMN priority TEXT NOT NULL DEFAULT 'normal'`,
	`ALTER TABLE parents ADD COLUMN follow_up_to TEXT REFERENCES parents(id)`,
	`ALTER TABLE input_requests ADD COLUMN conflict TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE publications ADD COLUMN published_base TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE publications ADD COLUMN merge_base TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE publications ADD COLUMN merge_method TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE parents ADD COLUMN delivery TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE parents ADD COLUMN github_project TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_links ADD COLUMN managed_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_links ADD COLUMN github TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_links ADD COLUMN synced_at TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE review_links ADD COLUMN sync_error TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE parents ADD COLUMN requester TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE parents ADD COLUMN request_key TEXT`,
	`ALTER TABLE parents ADD COLUMN request_hash TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE input_requests ADD COLUMN discussion TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE parents ADD COLUMN submitted_check TEXT`,
	`ALTER TABLE parents ADD COLUMN routed INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE subtasks ADD COLUMN key TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN prompt TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN harness TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN base_commit TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN landing_commit TEXT`,
	`ALTER TABLE subtasks ADD COLUMN required INTEGER NOT NULL DEFAULT 1`,
	`ALTER TABLE subtasks ADD COLUMN corrective INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE subtasks ADD COLUMN held INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE subtasks ADD COLUMN needs_input INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE subtasks ADD COLUMN merge_requested INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE subtasks ADD COLUMN check_text TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE subtasks ADD COLUMN corrects TEXT NOT NULL DEFAULT ''`,
}
