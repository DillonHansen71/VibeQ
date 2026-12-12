package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"vibeq/internal/github"
)

// ReviewLink keeps the last GitHub observation and the local report separate.
// A locally reported merge can never complete a hosted task.
type ReviewLink struct {
	URL       string         `json:"url"`
	State     string         `json:"state"`
	UpdatedAt string         `json:"updated_at"`
	GitHub    *github.Review `json:"github,omitempty"`
	SyncedAt  string         `json:"synced_at,omitempty"`
	SyncError string         `json:"sync_error,omitempty"`
	ManagedID string         `json:"managed_id,omitempty"`
	Part      string         `json:"part,omitempty"`
}

var ReviewStates = []string{"open", "changes", "approved", "merged", "closed"}

func (pr ReviewLink) Label() string {
	if pr.Part != "" {
		return pr.Part + " · " + pr.statusLabel()
	}
	return pr.statusLabel()
}

func (pr ReviewLink) statusLabel() string {
	if pr.SyncError != "" {
		if pr.GitHub == nil {
			return "Refresh failed · reported " + pr.State
		}
		return "Last known · " + pr.GitHub.Summary()
	}
	if pr.GitHub != nil {
		return pr.GitHub.Summary()
	}
	if pr.ManagedID != "" {
		return "GitHub · awaiting first refresh"
	}
	return pr.State
}

func (pr ReviewLink) SearchText() string {
	text := pr.Label() + " · " + pr.URL
	if pr.GitHub != nil {
		r := pr.GitHub
		text += " · " + r.Title + " · " + r.Head + " → " + r.Base
		if len(r.Failing) > 0 {
			text += " · " + strings.Join(r.Failing, ", ")
		}
	}
	return text
}

const reviewCols = `parent_id,url,state,updated_at,github,synced_at,sync_error,managed_id`

func scanReview(row scanner) (string, ReviewLink, error) {
	var parent, raw string
	var pr ReviewLink
	err := row.Scan(&parent, &pr.URL, &pr.State, &pr.UpdatedAt, &raw, &pr.SyncedAt, &pr.SyncError, &pr.ManagedID)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &pr.GitHub)
	}
	return parent, pr, err
}

func (s *Store) Review(parent, url string) (ReviewLink, error) {
	_, pr, err := scanReview(s.db.QueryRow("SELECT "+reviewCols+" FROM review_links WHERE parent_id=? AND url=?", parent, url))
	return pr, err
}

var ErrReviewChanged = errors.New("this link changed. Reopen it to see the latest report")

// SaveObservation compares the displayed row as well as the previous sync,
// so a slow response cannot undo a newer one or recreate a deleted link.
// Keep the last good observation on errors and avoid bumping task history
// each time we see identical data.
func (s *Store) SaveObservation(parent string, pr ReviewLink, r github.Review, fetchErr error) error {
	var raw, failure string
	if fetchErr != nil {
		failure = fetchErr.Error()
	} else {
		ref, err := github.ParseLink(pr.URL)
		if err != nil || ref.Number != r.Number {
			return fmt.Errorf("this GitHub review does not match the link")
		}
		encoded, err := json.Marshal(r)
		if err != nil {
			return err
		}
		raw = string(encoded)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	res, err := tx.Exec(`UPDATE review_links SET
		updated_at=CASE WHEN sync_error!=? OR (?!='' AND github!=?) THEN ? ELSE updated_at END,
		github=CASE WHEN ?!='' THEN ? ELSE github END,
		synced_at=CASE WHEN ?='' THEN ? ELSE synced_at END,sync_error=?
		WHERE parent_id=? AND url=? AND updated_at=? AND synced_at=? AND managed_id=?`,
		failure, raw, raw, now, raw, raw, failure, now, failure, parent, pr.URL, pr.UpdatedAt, pr.SyncedAt, pr.ManagedID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrReviewChanged
	}
	if pr.ManagedID != "" {
		if err := observePublication(tx, parent, pr, r, fetchErr != nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LinkReview(parent, raw, state string) error {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.Trim(u.Path, "/") == "" || len(raw) > 2048 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return fmt.Errorf("paste a full pull request link without credentials")
	}
	// Keep the review itself, not a tracking query or a single comment.
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
	link := strings.TrimRight(u.String(), "/")
	if state != "" && !slices.Contains(ReviewStates, state) {
		return fmt.Errorf("choose open, changes, approved, merged or closed")
	}
	if _, err := s.GetParent(parent); err != nil {
		return fmt.Errorf("cannot find task %s: %w", parent, err)
	}
	res, err := s.db.Exec(`INSERT INTO review_links(parent_id,url,state,updated_at)
		VALUES(?,?,coalesce(nullif(?,''),'open'),?)
		ON CONFLICT(parent_id,url) DO UPDATE SET state=excluded.state,updated_at=excluded.updated_at WHERE ?!='' AND managed_id=''`,
		parent, link, state, Now(), state)
	if err == nil && state != "" {
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("this pull request is tracked by GitHub. Refresh it to see the latest status")
		}
	}
	return err
}

// EditReview guards against overwriting a newer report from another client.
func (s *Store) EditReview(parent string, link ReviewLink, state string) error {
	if state != "remove" && !slices.Contains(ReviewStates, state) {
		return fmt.Errorf("unknown review status")
	}
	query := `UPDATE review_links SET state=?,updated_at=? WHERE parent_id=? AND url=? AND updated_at=? AND managed_id=''`
	args := []any{state, Now(), parent, link.URL, link.UpdatedAt}
	if state == "remove" {
		query = `DELETE FROM review_links WHERE parent_id=? AND url=? AND updated_at=? AND managed_id=''`
		args = args[2:]
	}
	res, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrReviewChanged
	}
	return nil
}
