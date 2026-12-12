package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"vibeq/internal/config"
)

// Normal priority is also the default for older requests. Empty input
// stays empty in submission receipts so their retry keys remain valid.
func Priority(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "normal":
		return "normal", nil
	case "high":
		return "high", nil
	case "low":
		return "low", nil
	}
	return "", errors.New("choose high, normal or low priority")
}

func priorityRank(p string) int {
	switch p {
	case "high":
		return 0
	case "low":
		return 2
	}
	return 1
}

// CompareQueue follows NextActionable within a lane. A higher priority
// never bypasses a prerequisite, an approval, or the merge queue.
func CompareQueue(a, b Parent) int {
	if n := priorityRank(a.Priority) - priorityRank(b.Priority); n != 0 {
		return n
	}
	if n := strings.Compare(a.CreatedAt, b.CreatedAt); n != 0 {
		return n
	}
	return strings.Compare(a.ID, b.ID)
}

func (p Parent) Manageable() bool {
	if p.Routed || p.NeedsInput || p.CandidateCommit != "" || p.LandingCommit != "" || p.MergeRequested {
		return false
	}
	switch p.Status {
	case "backlog", "queued", "paused", "cancelled":
		return true
	}
	return false
}

type QueueChange struct {
	Action string
	Value  string
}

var ErrQueueChanged = errors.New("This request changed or already started. Refresh it before making another change.")

// Manage locks the current version before reading dependents or changing
// assignment. A simultaneous worker uses the same updated_at in StartWork.
// Either it starts the version it picked, or the user's edit wins.
func (s *Store) Manage(seen Parent, change QueueChange) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := scanParent(tx.QueryRow("SELECT "+parentCols+" FROM parents WHERE id=?", seen.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrQueueChanged
	}
	if err != nil {
		return err
	}
	if p.UpdatedAt != seen.UpdatedAt || !p.Manageable() || p.Status != seen.Status {
		return ErrQueueChanged
	}
	if p.Status == "cancelled" && change.Action != "restore" {
		return errors.New("restore this cancelled request to Backlog first")
	}
	switch change.Action {
	case "priority":
		if strings.TrimSpace(change.Value) == "" {
			return errors.New("choose a priority")
		}
		p.Priority, err = Priority(change.Value)
		if err != nil {
			return err
		}
	case "assign":
		if err := p.reassign(change.Value); err != nil {
			return err
		}
	case "pause":
		if p.Status != "queued" && p.Status != "backlog" {
			return errors.New("choose a queued or saved request to pause")
		}
		p.Status = "paused"
	case "start":
		if p.Status != "backlog" || change.Value == "" {
			return errors.New("choose a saved request to start")
		}
		p.Status, p.BaseCommit = "queued", change.Value
	case "resume":
		if p.Status != "paused" || change.Value == "" {
			return errors.New("choose a paused request to resume")
		}
		p.Status, p.BaseCommit = "queued", change.Value
	case "cancel":
		var id string
		err := tx.QueryRow(`SELECT t.id FROM task_dependencies d JOIN parents t ON d.parent_id=t.id
			WHERE d.required_id=? AND t.status!='cancelled' ORDER BY t.created_at LIMIT 1`, p.ID).Scan(&id)
		if err == nil {
			return fmt.Errorf("another request (%s) waits for this one. Change its order with w or cancel it first", id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		p.Status = "cancelled"
	case "restore":
		if p.Status != "cancelled" {
			return errors.New("choose a cancelled request to restore")
		}
		var id string
		err := tx.QueryRow(`SELECT t.id FROM task_dependencies d JOIN parents t ON d.required_id=t.id
			WHERE d.parent_id=? AND t.status='cancelled' ORDER BY t.created_at LIMIT 1`, p.ID).Scan(&id)
		if err == nil {
			return fmt.Errorf("restore the earlier request %s first", id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		p.Status = "backlog"
	default:
		return errors.New("choose pause, resume, cancel, restore, priority or assign")
	}
	result, err := tx.Exec(`UPDATE parents SET status=?,priority=?,profile=?,config_snapshot=?,base_commit=?,updated_at=?
		WHERE id=? AND updated_at=? AND routed=0 AND needs_input=0
		AND NOT EXISTS(SELECT 1 FROM subtasks WHERE parent_id=parents.id)
		AND NOT EXISTS(SELECT 1 FROM phase_attempts WHERE parent_id=parents.id)`,
		p.Status, p.Priority, p.Profile, p.ConfigSnapshot, p.BaseCommit, Now(), p.ID, p.UpdatedAt)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrQueueChanged
	}
	return tx.Commit()
}

// Change only the saved assignment. In particular, never copy newer
// project commands, merge preferences or publishing access onto a card.
func (p *Parent) reassign(name string) error {
	name = strings.TrimSpace(name)
	cfg, err := config.Parse(p.ConfigSnapshot)
	if err != nil {
		return errors.New("could not read the roles saved with this request")
	}
	p.Profile = cfg.Profile.Name
	switch name {
	case "project":
		name = ""
	case "auto":
	default:
		if !cfg.HasProfile(name) {
			return errors.New("choose a role saved with this request, auto or project")
		}
		p.Profile = name
	}
	var snapshot map[string]json.RawMessage
	if p.ConfigSnapshot != "" {
		if err := json.Unmarshal([]byte(p.ConfigSnapshot), &snapshot); err != nil {
			return err
		}
	}
	if snapshot == nil {
		snapshot = map[string]json.RawMessage{}
	}
	if name == "" {
		delete(snapshot, "assignment")
	} else {
		raw, err := json.Marshal(name)
		if err != nil {
			return err
		}
		snapshot["assignment"] = raw
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	p.ConfigSnapshot = string(raw)
	return nil
}
