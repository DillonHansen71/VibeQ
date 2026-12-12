package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"vibeq/internal/github"
)

const (
	// Local delivery uses an empty value for compatibility with old snapshots.
	DeliverReview = "review" // Done once every required PR is open.
	DeliverGitHub = "github" // Done after GitHub reports each merge and we verify it.
)

func (p Parent) Hosted() bool { return p.Delivery == DeliverReview || p.Delivery == DeliverGitHub }

// A Publication is one independently reviewable change. WorkID is the
// parent ID for a single change or the specific child ID for a split task.
// Candidate is the locally checked revision. PublishedCommit changes only
// after the remote has acknowledged that exact revision.
type Publication struct {
	WorkID          string `json:"work_id"`
	ParentID        string `json:"parent_id"`
	Title           string `json:"title"`
	BaseCommit      string `json:"base_commit"`
	Candidate       string `json:"candidate"`
	PublishedCommit string `json:"published_commit,omitempty"`
	PublishedBase   string `json:"published_base,omitempty"`
	MergeCommit     string `json:"merge_commit,omitempty"`
	MergeBase       string `json:"merge_base,omitempty"`
	MergeMethod     string `json:"merge_method,omitempty"`
	URL             string `json:"url,omitempty"`
	State           string `json:"state"`
	Failure         string `json:"failure,omitempty"`
	Revision        string `json:"-"`
	UpdatedAt       string `json:"updated_at"`
	NextCheck       string `json:"-"`
}

func (p Publication) Branch() string { return "vibeq/" + p.WorkID }
func (p Publication) Child() string {
	if p.WorkID == p.ParentID {
		return ""
	}
	return p.WorkID
}
func (p Publication) AwaitingApproval() bool { return p.State == "ready" || p.State == "failed" }

const publicationCols = `work_id,parent_id,title,base_commit,candidate,published_commit,merge_commit,url,state,failure,revision,updated_at,next_check,merge_base,merge_method,published_base`

func scanPublication(row scanner) (Publication, error) {
	var p Publication
	err := row.Scan(&p.WorkID, &p.ParentID, &p.Title, &p.BaseCommit, &p.Candidate, &p.PublishedCommit, &p.MergeCommit, &p.URL, &p.State, &p.Failure, &p.Revision, &p.UpdatedAt, &p.NextCheck, &p.MergeBase, &p.MergeMethod, &p.PublishedBase)
	return p, err
}

func (s *Store) Publication(work string) (Publication, error) {
	return scanPublication(s.db.QueryRow("SELECT "+publicationCols+" FROM publications WHERE work_id=?", work))
}

func (t Task) Publication(work string) (Publication, bool) {
	for _, p := range t.Publications {
		if p.WorkID == work {
			return p, true
		}
	}
	return Publication{}, false
}

func (t Task) ManagedReview(work string) (ReviewLink, bool) {
	for _, pr := range t.Reviews {
		if pr.ManagedID == work && work != "" {
			return pr, true
		}
	}
	return ReviewLink{}, false
}

// Record the exact public branch and revision before asking for permission.
// This transition cannot also make anything eligible for local landing.
func (s *Store) ReadyToPublish(p Publication) error {
	if p.WorkID == "" || p.Candidate == "" || p.BaseCommit == "" || p.Title == "" {
		return fmt.Errorf("incomplete publication details")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	var res sql.Result
	if p.WorkID == p.ParentID {
		res, err = tx.Exec(`UPDATE parents SET status='review',merge_requested=0,updated_at=?
			WHERE id=? AND status='running' AND delivery IN ('github','review') AND candidate_commit=? AND needs_input=0`, now, p.ParentID, p.Candidate)
	} else {
		res, err = tx.Exec(`UPDATE subtasks SET status='review',merge_requested=0,updated_at=?
			WHERE id=? AND parent_id=? AND status='running' AND candidate_commit=? AND needs_input=0
			AND EXISTS(SELECT 1 FROM parents WHERE id=? AND delivery IN ('github','review'))`, now, p.WorkID, p.ParentID, p.Candidate, p.ParentID)
	}
	if err = onePublication(res, err); err != nil {
		return err
	}
	if err = onePublication(tx.Exec(`INSERT INTO publications(work_id,parent_id,title,base_commit,candidate,state,updated_at)
		VALUES(?,?,?,?,?,'ready',?) ON CONFLICT(work_id) DO UPDATE SET
		base_commit=excluded.base_commit,candidate=excluded.candidate,state='ready',failure='',revision='',updated_at=excluded.updated_at
		WHERE publications.parent_id=excluded.parent_id AND publications.state='validating'`,
		p.WorkID, p.ParentID, p.Title, p.BaseCommit, p.Candidate, now)); err != nil {
		return err
	}
	return tx.Commit()
}

var ErrPublicationChanged = errors.New("the review changed. Reopen it to check the latest revision")

func onePublication(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrPublicationChanged
	}
	return nil
}

func (s *Store) QueuePublication(p Publication) error {
	if !p.AwaitingApproval() {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := onePublication(tx.Exec(`UPDATE publications SET state='queued',failure='',updated_at=?
		WHERE work_id=? AND parent_id=? AND state=? AND candidate=? AND updated_at=?`, Now(), p.WorkID, p.ParentID, p.State, p.Candidate, p.UpdatedAt)); err != nil {
		return err
	}
	if err := s.recordApproval(tx, p.ParentID, p.Child(), "publish", p.Candidate); err != nil {
		return err
	}
	return tx.Commit()
}

// NextPublication takes a separate network slot. A slow host does not keep
// local merges from landing or consume a work slot while waiting on reviews.
func (s *Store) NextPublication(busy []string) (Publication, bool, error) {
	p, err := scanPublication(s.db.QueryRow(`SELECT `+publicationCols+` FROM publications
		WHERE parent_id NOT IN (SELECT value FROM json_each(?))
		AND state IN ('queued','verifying','merging')
		ORDER BY updated_at,work_id LIMIT 1`, busyParents(busy)))
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, false, nil
	}
	return p, err == nil, err
}

// Use a separate read slot for refreshes. Long project checks on an approved
// merge should not prevent other reviews from receiving new feedback.
func (s *Store) NextRefresh(busy []string, due string) (Publication, bool, error) {
	p, err := scanPublication(s.db.QueryRow(`SELECT `+publicationCols+` FROM publications
		WHERE parent_id NOT IN (SELECT value FROM json_each(?))
		AND state IN ('watching','closed','changed','merge_failed','confirming','revision_failed') AND next_check<=?
		ORDER BY next_check,updated_at,work_id LIMIT 1`, busyParents(busy), due))
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, false, nil
	}
	return p, err == nil, err
}

// PublicationFailed preserves both the approved candidate and the previous
// public revision. A retry uses the same branch and looks up the existing PR.
func (s *Store) PublicationFailed(p Publication, err error) error {
	state := "failed"
	switch p.State {
	case "verifying":
		state = "verify_failed"
	case "revising":
		state = "revision_failed"
	case "rechecking":
		state = "changed"
	case "merging":
		state = "merge_failed"
	case "queued":
	default:
		return ErrPublicationChanged
	}
	return onePublication(s.db.Exec(`UPDATE publications SET state=?, failure=?, updated_at=?,next_check=''
		WHERE work_id=? AND state=? AND updated_at=?`, state, err.Error(), Now(), p.WorkID, p.State, p.UpdatedAt))
}

func (s *Store) Published(p Publication, ref github.Reference) error {
	if p.State != "queued" || p.URL != "" && !strings.EqualFold(p.URL, ref.URL()) {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var project string
	if err = tx.QueryRow(`SELECT github_project FROM parents WHERE id=?`, p.ParentID).Scan(&project); err != nil {
		return err
	}
	if ref.Number <= 0 || !github.ValidProject(project) || !strings.EqualFold(project, ref.Project) {
		return ErrPublicationChanged
	}
	now := Now()
	if err = onePublication(tx.Exec(`UPDATE publications SET state='watching',published_commit=candidate,published_base=base_commit,
		url=?,updated_at=?,next_check='',failure='',merge_method='',merge_base=''
		WHERE work_id=? AND state='queued' AND updated_at=? AND candidate=?`, ref.URL(), now, p.WorkID, p.UpdatedAt, p.Candidate)); err != nil {
		return err
	}
	// Clear the previous head's checks. The first sync runs immediately.
	if err = onePublication(tx.Exec(`INSERT INTO review_links(parent_id,url,state,updated_at,managed_id)
		VALUES(?,?,'open',?,?) ON CONFLICT(parent_id,url) DO UPDATE SET
		managed_id=excluded.managed_id,github='',sync_error='',synced_at='',updated_at=excluded.updated_at
		WHERE review_links.managed_id='' OR review_links.managed_id=excluded.managed_id`,
		p.ParentID, ref.URL(), now, p.WorkID)); err != nil {
		return err
	}
	return tx.Commit()
}

// Only a matching observation of a VibeQ-managed branch can release the
// corresponding work. A human-entered label (including "merged") never does.
func observePublication(tx *sql.Tx, parent string, link ReviewLink, review github.Review, failed bool) error {
	p, err := scanPublication(tx.QueryRow("SELECT "+publicationCols+" FROM publications WHERE work_id=? AND parent_id=? AND url=?", link.ManagedID, parent, link.URL))
	if err != nil {
		return err
	}
	switch p.State {
	case "watching", "changed", "closed", "merge_failed", "confirming", "revision_failed":
	default:
		return nil // Do not replace a pending decision, edit or verification.
	}
	var target string
	if err = tx.QueryRow("SELECT target_branch FROM parents WHERE id=?", parent).Scan(&target); err != nil {
		return err
	}
	state, reason, delay := "watching", "", 2*time.Minute
	switch {
	case failed:
		state, reason, delay = p.State, p.Failure, 5*time.Minute
	case review.Fork || review.Head != p.Branch() || review.Base != target:
		state, reason, delay = "changed", "The pull request now uses a different branch. Check it on GitHub.", 10*time.Minute
	case review.HeadCommit != p.PublishedCommit:
		state, reason = "changed", "The GitHub branch changed outside VibeQ. Review the new revision before continuing."
		if p.State == state && p.Revision == review.HeadCommit && p.Failure != "" {
			reason = p.Failure
		}
	case review.State == "merged":
		state = "verifying"
	case review.State == "closed":
		state, reason, delay = "closed", "The pull request was closed without merging. Reopen it on GitHub to continue.", 15*time.Minute
	case p.State == "confirming":
		state, reason = "merge_failed", "GitHub has not confirmed the merge yet. Refresh the review before trying again."
	case p.State == "merge_failed" || p.State == "revision_failed":
		state, reason = p.State, p.Failure
	}
	next := time.Now().UTC().Add(delay).Format(TimeLayout)
	merge := ""
	if state == "verifying" {
		merge = review.MergeCommit
	}
	if err = onePublication(tx.Exec(`UPDATE publications SET state=?,failure=?,merge_commit=?,next_check=?,
			updated_at=CASE WHEN state!=? OR failure!=? THEN ? ELSE updated_at END WHERE work_id=?`,
		state, reason, merge, next, state, reason, Now(), p.WorkID)); err != nil {
		return err
	}
	return updateHostedParent(tx, parent)
}

// The hosted finish line is independent of local branch activity. An
// approved review or a closed PR is not evidence of a GitHub merge.
func updateHostedParent(tx *sql.Tx, id string) error {
	var delivery, status string
	var children, required, opened, merged int
	if err := tx.QueryRow(`SELECT delivery,status,
		(SELECT count(*) FROM subtasks WHERE parent_id=parents.id),
		(SELECT count(*) FROM subtasks WHERE parent_id=parents.id AND required=1),
		(SELECT count(*) FROM publications p JOIN review_links r ON r.parent_id=p.parent_id AND r.managed_id=p.work_id AND r.url=p.url
			WHERE p.parent_id=parents.id AND r.github!='' AND p.state IN ('watching','verifying','merged')),
		(SELECT count(*) FROM publications WHERE parent_id=parents.id AND state='merged')
		FROM parents WHERE id=?`, id).Scan(&delivery, &status, &children, &required, &opened, &merged); err != nil {
		return err
	}
	required = max(1, required)
	next := "running"
	if children == 0 {
		next = "review"
	}
	if merged == required {
		next = "complete"
	} else if delivery == DeliverReview && opened == required {
		next = "published"
	}
	if next == status {
		return nil
	}
	_, err := tx.Exec(`UPDATE parents SET status=?,updated_at=? WHERE id=?`, next, Now(), id)
	return err
}

// ConfirmHostedMerge is called only after fetching the target and checking
// that it includes the merge GitHub reported. Dependent children can now
// start from the actual combined code, including squash/rebase merges.
func (s *Store) ConfirmHostedMerge(p Publication) error {
	if p.State != "verifying" || p.MergeCommit == "" {
		return ErrPublicationChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	if err = onePublication(tx.Exec(`UPDATE publications SET state='merged',updated_at=?,failure='' WHERE work_id=? AND state='verifying' AND updated_at=? AND merge_commit=?`, now, p.WorkID, p.UpdatedAt, p.MergeCommit)); err != nil {
		return err
	}
	if p.Child() != "" {
		if err = onePublication(tx.Exec(`UPDATE subtasks SET status='complete',updated_at=? WHERE id=? AND parent_id=? AND status='review'`, now, p.WorkID, p.ParentID)); err != nil {
			return err
		}
	}
	if err = updateHostedParent(tx, p.ParentID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetReviewBase records the remote tip before planning. Never switch the
// base of an implementation after work is underway.
func (s *Store) SetReviewBase(id, commit string) error {
	return onePublication(s.db.Exec(`UPDATE parents SET base_commit=?,updated_at=?
		WHERE id=? AND delivery IN ('review','github') AND routed=0 AND status='running'
		AND candidate_commit IS NULL`, commit, Now(), id))
}

func (s *Store) RetryVerification(p Publication) error {
	return onePublication(s.db.Exec(`UPDATE publications SET state=CASE WHEN merge_commit='' THEN 'watching' ELSE 'verifying' END,
		next_check='',failure='',updated_at=?
		WHERE work_id=? AND state='verify_failed' AND updated_at=?`, Now(), p.WorkID, p.UpdatedAt))
}

// PublicationDecision identifies the exact candidate, destination and stage.
// A publishing decision must be handled explicitly. Generic "accept" never
// sends code to a remote server.
func (t Task) PublicationDecision(p Publication) (Decision, bool) {
	title, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
	d := Decision{
		Kind: "pull_request", ParentID: t.ID, Title: title, Requester: t.Requester,
		Branch: t.TargetBranch, Project: t.Project, SubtaskID: p.Child(), Candidate: p.Candidate,
		ReviewURL: p.URL, WaitingFrom: p.UpdatedAt,
	}
	for _, s := range t.Subtasks {
		if s.ID == p.Child() {
			d.SubtaskKey = s.Key
			break
		}
	}
	link, _ := t.ManagedReview(p.WorkID)
	switch {
	case p.AwaitingApproval():
		d.Kind, d.Action = "publish", "publish"
		d.Message = "Open a pull request on " + t.Project + " into " + t.TargetBranch + "?"
		if p.URL != "" {
			d.Message = "Send the revised change to " + p.URL + "?"
		}
		if p.Failure != "" {
			d.Message = p.Failure + " · " + d.Message
		}
		d.Proposal = p.Title + " · " + p.Branch() + " → " + t.TargetBranch
	case p.State == "verify_failed":
		d.Action, d.Message = "verify", p.Failure
	case p.State == "closed" || p.State == "changed":
		d.Action, d.Message = "refresh", p.Failure
		if p.CanRecheck(t.TargetBranch, link) {
			d.Action = "recheck"
			d.Candidate = link.GitHub.HeadCommit
		}
	case p.State == "revision_failed":
		d.Action, d.Message = "revise", p.Failure
	case p.State == "merge_failed":
		d.Action, d.Message = "refresh", p.Failure
	case p.State == "confirming" && link.SyncError != "":
		d.Action, d.Message = "refresh", link.SyncError
	case p.State == "watching":
		d.WaitingFrom = link.UpdatedAt
		if link.SyncError != "" {
			d.Action, d.Message = "refresh", link.SyncError
		} else if t.Delivery == DeliverGitHub && p.CanMergeHosted(t.TargetBranch, link) {
			d.Action, d.TargetCommit = "merge_github", link.GitHub.BaseCommit
			d.Message = fmt.Sprintf("GitHub #%d is ready. Merge into %s on %s?", link.GitHub.Number, t.TargetBranch, t.Project)
			d.Proposal = p.Title
		} else if r := link.GitHub; r != nil && (r.Decision == "changes_requested" || r.Checks == "failed" || r.Mergeable == "conflicting") {
			d.Action = "revise"
			d.Message = r.Summary() + ". Review the feedback and choose what to change."
		} else {
			return Decision{}, false
		}
	default:
		return Decision{}, false
	}
	d.ID = Hash(strings.Join([]string{"github", p.WorkID, d.Candidate, d.TargetCommit, t.Project, t.TargetBranch, p.State, p.URL, p.Title, d.Action, d.WaitingFrom}, "\n"))[:24]
	return d, true
}

func (t Task) HostedProgress() string {
	if t.Status == "complete" {
		return "Merged on GitHub"
	}
	required := max(1, len(t.Subtasks))
	var ready, merged, opened int
	status := ""
	for _, p := range t.Publications {
		switch p.State {
		case "failed":
			return "Publish failed"
		case "verify_failed":
			return "Verify merge"
		case "merge_failed":
			return "Check GitHub merge"
		case "merging", "confirming":
			status = "Merging on GitHub"
		case "revision_failed":
			return "Revision failed"
		case "closed":
			return "PR closed"
		case "changed":
			return "PR changed"
		case "ready":
			ready++
		case "queued":
			status = "Publishing"
		case "revising", "validating":
			status = "Revising"
		case "rechecking":
			status = "Checking PR edits"
		case "verifying":
			status = "Verifying merge"
		case "watching":
			opened++
			if d, ok := t.PublicationDecision(p); ok {
				if d.Action == "merge_github" {
					return "Ready to merge on GitHub"
				}
				if d.Action == "refresh" {
					return "Refresh failed"
				}
				return "PR needs work"
			}
		case "merged":
			merged++
		}
	}
	switch {
	case ready == 1:
		return "Approve PR"
	case ready > 1:
		return fmt.Sprintf("%d PRs to approve", ready)
	case status != "":
		return status
	case t.Status == "published":
		return "PRs opened"
	case required > 1 && (opened > 0 || merged > 0):
		return fmt.Sprintf("%d/%d PRs merged", merged, required)
	case opened > 0:
		return "On GitHub"
	default:
		return "Working"
	}
}

func (s *Store) RespondPublication(d Decision) error {
	work := d.SubtaskID
	if work == "" {
		work = d.ParentID
	}
	snap, err := s.TaskSnapshot(d.ParentID)
	if err != nil {
		return err
	}
	t := snap.Tasks[0]
	p, ok := t.Publication(work)
	if !ok {
		return ErrPublicationChanged
	}
	current, ok := t.PublicationDecision(p)
	if !ok || current.ID != d.ID || current.Action != d.Action {
		return ErrPublicationChanged
	}
	switch current.Action {
	case "publish":
		return s.QueuePublication(p)
	case "verify":
		return s.RetryVerification(p)
	default:
		return ErrPublicationChanged
	}
}
