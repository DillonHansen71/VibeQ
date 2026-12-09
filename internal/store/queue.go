package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// Busy parents are owned by the project's worker until their job returns.
// Bind them as one parameter, including an empty array for the idle queue.
func busyParents(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(ids)
	return string(data)
}

// NextLanding orders ready parents and children together. A branch reserved
// by crash recovery can only be picked up by the owner of its open attempt.
func (s *Store) NextLanding(busy []string) (parent, child string, err error) {
	if err = s.releaseHeldSubtasks(); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT parent,child FROM (
        SELECT id AS parent,'' AS child,target_branch,updated_at FROM parents
        WHERE status='merge_pending' AND merge_requested=1 AND needs_input=0
        UNION ALL
        SELECT s.parent_id,s.id,p.target_branch,s.updated_at FROM subtasks s JOIN parents p ON p.id=s.parent_id
        WHERE s.status='merge_pending' AND s.merge_requested=1 AND s.needs_input=0 AND s.held=0
    ) AS ready WHERE parent NOT IN (SELECT value FROM json_each(?))
        AND NOT EXISTS (SELECT 1 FROM branch_queues q WHERE q.branch=ready.target_branch AND q.holder_parent_id!=ready.parent)
        AND NOT EXISTS (SELECT 1 FROM merge_attempts a WHERE a.branch=ready.target_branch AND a.status='open'
            AND (a.parent_id!=ready.parent OR IFNULL(a.subtask_id,'')!=ready.child))
    ORDER BY updated_at,parent,child LIMIT 1`, busyParents(busy)).Scan(&parent, &child)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return
}
