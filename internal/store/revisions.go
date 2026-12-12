package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"vibeq/internal/github"
)

func (p Publication) MatchesReview(target string, link ReviewLink) bool {
	r := link.GitHub
	return p.WorkID != "" && link.ManagedID == p.WorkID && link.URL == p.URL && link.SyncError == "" &&
		r != nil && !r.Fork && r.Head == p.Branch() && r.Base == target && r.HeadCommit != ""
}

func (p Publication) CanRevise(target string, link ReviewLink) bool {
	return (p.State == "watching" || p.State == "revision_failed" || p.State == "merge_failed") && p.MatchesReview(target, link) &&
		link.GitHub.State == "open" && link.GitHub.HeadCommit == p.PublishedCommit
}

func (p Publication) CanRecheck(target string, link ReviewLink) bool {
	return p.State == "changed" && p.MatchesReview(target, link) && p.PublishedCommit != "" &&
		(link.GitHub.State == "open" || link.GitHub.State == "merged") && link.GitHub.HeadCommit != p.PublishedCommit
}

// A changed head can include executable project files. A refresh only
// displays it. Queue checks solely for the exact revision the user chose.
func (s *Store) RequestRecheck(parent string, link ReviewLink, head string) error {
	ref, err := github.ParseLink(link.URL)
	if err != nil || link.GitHub == nil || link.GitHub.Number != ref.Number || link.GitHub.HeadCommit != head {
		return ErrReviewChanged
	}
	snap, err := s.TaskSnapshot(parent)
	if err != nil {
		return err
	}
	t := snap.Tasks[0]
	p, ok := t.Publication(link.ManagedID)
	if !ok || !strings.EqualFold(t.Project, ref.Project) || !p.CanRecheck(t.TargetBranch, link) {
		return ErrPublicationChanged
	}
	return onePublication(s.db.Exec(`UPDATE publications SET state='rechecking',revision=?,failure='',updated_at=?
		WHERE parent_id=? AND work_id=? AND state='changed' AND updated_at=? AND EXISTS(
		SELECT 1 FROM review_links r WHERE r.parent_id=publications.parent_id AND r.managed_id=publications.work_id
		AND r.url=publications.url AND r.updated_at=? AND r.sync_error='' AND json_extract(r.github,'$.head_commit')=?)`,
		head, Now(), parent, p.WorkID, p.UpdatedAt, link.UpdatedAt, head))
}

// Accept only a checked version. Re-read its GitHub state before a
// dependent can start, even when it was already merged on GitHub.
func (s *Store) Rechecked(p Publication) error {
	if p.State != "rechecking" || p.Revision == "" || p.PublishedCommit == p.Revision {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	if err = onePublication(tx.Exec(`UPDATE publications SET state='watching',candidate=?,published_commit=?,revision='',
		updated_at=?,next_check='',failure='' WHERE work_id=? AND state='rechecking' AND updated_at=? AND revision=?`,
		p.Revision, p.Revision, now, p.WorkID, p.UpdatedAt, p.Revision)); err != nil {
		return err
	}
	if p.Child() == "" {
		err = onePublication(tx.Exec(`UPDATE parents SET candidate_commit=?,updated_at=?
			WHERE id=? AND candidate_commit=? AND status='review'`, p.Revision, now, p.ParentID, p.PublishedCommit))
	} else {
		err = onePublication(tx.Exec(`UPDATE subtasks SET candidate_commit=?,updated_at=?
			WHERE id=? AND parent_id=? AND candidate_commit=? AND status='review'`, p.Revision, now, p.WorkID, p.ParentID, p.PublishedCommit))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// RequestRevision captures only the instructions chosen by the user.
// Comments never trigger work on their own. Checking the displayed link and
// the published head together prevents an edit from crossing PRs or versions.
func (s *Store) RequestRevision(parent string, link ReviewLink, instructions string) error {
	instructions = strings.TrimSpace(instructions)
	if instructions == "" || utf8.RuneCountInString(instructions) > 4000 || strings.ContainsRune(instructions, 0) {
		return fmt.Errorf("describe the change in 1 to 4,000 characters")
	}
	if link.ManagedID == "" {
		return fmt.Errorf("this link is tracked for reference. Only reviews opened by VibeQ can be revised")
	}
	if link.GitHub == nil || link.SyncError != "" || link.GitHub.State != "open" || link.GitHub.Fork {
		return fmt.Errorf("refresh the open GitHub review before requesting changes")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = onePublication(tx.Exec(`UPDATE publications SET state='revising',revision=?,failure='',updated_at=?
		WHERE work_id=? AND parent_id=? AND url=? AND state IN ('watching','revision_failed','merge_failed')
		AND published_commit=? AND EXISTS(SELECT 1 FROM review_links r
			WHERE r.parent_id=publications.parent_id AND r.url=publications.url AND r.managed_id=publications.work_id
			AND r.updated_at=? AND r.sync_error='' AND json_extract(r.github,'$.state')='open'
			AND json_extract(r.github,'$.head_commit')=publications.published_commit)`,
		instructions, Now(), link.ManagedID, parent, link.URL, link.GitHub.HeadCommit, link.UpdatedAt))
	if err != nil {
		return err
	}
	if err := updateHostedParent(tx, parent); err != nil {
		return err
	}
	return tx.Commit()
}

// Revisions use a normal agent slot. They should not block remote polling
// for other requests or run in excess of the project's concurrency limit.
func (s *Store) NextRevision(busy []string) (Publication, bool, error) {
	p, err := scanPublication(s.db.QueryRow(`SELECT `+publicationCols+` FROM publications WHERE state IN ('revising','rechecking')
		AND parent_id NOT IN (SELECT value FROM json_each(?)) ORDER BY updated_at,work_id LIMIT 1`, busyParents(busy)))
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, false, nil
	}
	return p, err == nil, err
}

// CommitRevision returns just this candidate to review and acceptance.
// Its previous PR stays open on the last approved head until the new change
// passes and receives an independent publication approval.
func (s *Store) CommitRevision(p Publication, base, commit, phaseID, summary string, tokens *int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	err = onePublication(tx.Exec(`UPDATE publications SET state='validating',updated_at=? WHERE work_id=?
		AND parent_id=? AND published_commit=? AND state='revising' AND updated_at=?`, now, p.WorkID, p.ParentID, p.PublishedCommit, p.UpdatedAt))
	if err != nil {
		return err
	}
	err = onePublication(tx.Exec(`UPDATE phase_attempts SET status='passed',commit_id=?,evidence=?,tokens=?,finished_at=?
		WHERE id=? AND parent_id=? AND coalesce(subtask_id,'')=? AND phase='pr_revision' AND status='running'`,
		commit, summary, tokens, now, phaseID, p.ParentID, p.Child()))
	if err != nil {
		return err
	}
	if p.Child() == "" {
		err = onePublication(tx.Exec(`UPDATE parents SET status='running',base_commit=?,candidate_commit=?,updated_at=?
			WHERE id=? AND status='review' AND candidate_commit=?`, base, commit, now, p.ParentID, p.PublishedCommit))
	} else {
		err = onePublication(tx.Exec(`UPDATE subtasks SET status='running',base_commit=?,candidate_commit=?,updated_at=?
			WHERE id=? AND parent_id=? AND status='review' AND candidate_commit=?`,
			base, commit, now, p.WorkID, p.ParentID, p.PublishedCommit))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (p Publication) CanSetAside() bool {
	return (p.AwaitingApproval() || p.State == "revision_failed") &&
		p.URL != "" && p.PublishedCommit != "" && p.PublishedBase != ""
}

// SetAsideRevision restores the last acknowledged pair of revisions locally.
// A refresh will surface any intervening external change. No branch moves.
func (s *Store) SetAsideRevision(p Publication) error {
	if !p.CanSetAside() {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	if err = onePublication(tx.Exec(`UPDATE publications SET state='watching',revision='',failure='',
		base_commit=published_base,candidate=published_commit,next_check='',updated_at=?
		WHERE work_id=? AND parent_id=? AND state=? AND updated_at=? AND candidate=? AND published_commit=? AND published_base=?`,
		now, p.WorkID, p.ParentID, p.State, p.UpdatedAt, p.Candidate, p.PublishedCommit, p.PublishedBase)); err != nil {
		return err
	}
	if p.Child() == "" {
		err = onePublication(tx.Exec(`UPDATE parents SET base_commit=?,candidate_commit=?,updated_at=?
			WHERE id=? AND candidate_commit=? AND status='review'`, p.PublishedBase, p.PublishedCommit, now, p.ParentID, p.Candidate))
	} else {
		err = onePublication(tx.Exec(`UPDATE subtasks SET base_commit=?,candidate_commit=?,updated_at=?
			WHERE id=? AND parent_id=? AND candidate_commit=? AND status='review'`,
			p.PublishedBase, p.PublishedCommit, now, p.WorkID, p.ParentID, p.Candidate))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
