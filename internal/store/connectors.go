package store

import (
	"context"
	"database/sql"
	"fmt"
)

// WithActor labels decisions in the project history. It grants no access
// on its own. Callers must check ownership and the requested permission.
func (s *Store) WithActor(name string) *Store {
	return &Store{db: s.db, actor: name}
}

func (s *Store) recordApproval(tx *sql.Tx, parent, child, action, revision string) error {
	who := "Local user"
	if s.actor != "" {
		who = "Bot · " + s.actor
	}
	_, err := tx.Exec(`INSERT INTO activity_events(parent_id,subtask_id,kind,step,status,source,revision)
		VALUES(?,?,'approval',?,'approved',?,?)`, parent, child, action, who, revision)
	return err
}

// OwnsTask uses the connector's private scope. The visible --from name
// deliberately grants no rights, even when it matches a bot's name.
func (s *Store) OwnsTask(ctx context.Context, scope, id string) (bool, error) {
	if len(scope) != 64 || id == "" {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_delegations WHERE scope=? AND parent_id=?)`, scope, id).Scan(&ok)
	return ok, err
}

// DelegatedCards reads the connection's cards in immutable creation order.
// Apply ownership before joining activity, even for a batch lookup. The
// caller projects these records into the short card format.
func (s *Store) DelegatedCards(ctx context.Context, scope, batch string) (Snapshot, error) {
	if len(scope) != 64 {
		return Snapshot{}, fmt.Errorf("invalid request list")
	}
	return s.cardList(ctx, `id IN (SELECT parent_id FROM task_delegations WHERE scope=?)
		  AND (?='' OR id IN (SELECT parent_id FROM task_batches WHERE batch_id=?))`, scope, batch, batch)
}

func (s *Store) cardList(ctx context.Context, condition string, args ...any) (Snapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+parentCols+` FROM parents WHERE `+condition+` ORDER BY rowid DESC`, args...)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	var parents []Parent
	for rows.Next() {
		p, err := scanParent(rows)
		if err != nil {
			return Snapshot{}, err
		}
		parents = append(parents, p)
	}
	if err := rows.Err(); err != nil {
		return Snapshot{}, err
	}
	if len(parents) == 0 {
		return Snapshot{}, nil
	}
	return s.snapshotTasks(parents, true)
}
