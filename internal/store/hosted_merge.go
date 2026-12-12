package store

import (
	"fmt"
	"strings"

	"vibeq/internal/github"
)

// CanMergeHosted only applies to an already published and checked head.
// Local merges use a separate queue and never grant permission to GitHub.
func (p Publication) CanMergeHosted(target string, link ReviewLink) bool {
	return (p.State == "watching" || p.State == "merge_failed") && p.MatchesReview(target, link) &&
		p.PublishedCommit == link.GitHub.HeadCommit && p.Candidate == p.PublishedCommit && link.GitHub.MergeBarrier() == ""
}

// Require both displayed revisions. A changed base invalidates a decision
// even when the pull request itself has not been edited.
func (s *Store) RequestHostedMerge(parent string, link ReviewLink, base, head, method string) error {
	if !github.ValidMergeMethod(method) {
		return fmt.Errorf("choose merge, squash or rebase")
	}
	snap, err := s.TaskSnapshot(parent)
	if err != nil {
		return err
	}
	t := snap.Tasks[0]
	p, ok := t.Publication(link.ManagedID)
	ref, err := github.ParseLink(link.URL)
	if !ok || err != nil || !strings.EqualFold(ref.Project, t.Project) || !t.Hosted() {
		return ErrPublicationChanged
	}
	saved, ok := t.ManagedReview(p.WorkID)
	if !ok || saved.URL != link.URL || saved.UpdatedAt != link.UpdatedAt || saved.GitHub == nil ||
		saved.GitHub.Number != ref.Number || saved.GitHub.BaseCommit != base || saved.GitHub.HeadCommit != head {
		return ErrReviewChanged
	}
	if msg := saved.GitHub.MergeBarrier(); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	if !p.CanMergeHosted(t.TargetBranch, saved) {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := onePublication(tx.Exec(`UPDATE publications SET state='merging',merge_base=?,merge_method=?,failure='',updated_at=?
		WHERE work_id=? AND parent_id=? AND published_commit=? AND state=? AND updated_at=? AND EXISTS (
			SELECT 1 FROM review_links r WHERE r.parent_id=publications.parent_id AND r.managed_id=publications.work_id
			AND r.url=publications.url AND r.updated_at=? AND r.sync_error='')`, base, method, Now(), p.WorkID, parent, head, p.State, p.UpdatedAt, saved.UpdatedAt)); err != nil {
		return err
	}
	if err := updateHostedParent(tx, parent); err != nil {
		return err
	}
	if err := s.recordApproval(tx, parent, p.Child(), "merge_github", head); err != nil {
		return err
	}
	return tx.Commit()
}

// A successful API call is still pending until a new observation and a
// separate target check confirm that the result is on the chosen branch.
func (s *Store) AwaitHostedMerge(p Publication) error {
	return onePublication(s.db.Exec(`UPDATE publications SET state='confirming',updated_at=?,next_check=''
		WHERE work_id=? AND state='merging' AND updated_at=? AND published_commit=? AND merge_base=?`,
		Now(), p.WorkID, p.UpdatedAt, p.PublishedCommit, p.MergeBase))
}
