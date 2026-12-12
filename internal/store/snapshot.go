package store

import (
	"database/sql"
	"strings"
)

const phaseCols = `id, parent_id, IFNULL(subtask_id,''), phase, status, IFNULL(criteria_hash, ''), IFNULL(commit_id, ''),
		IFNULL(evidence, ''), tokens, started_at, IFNULL(finished_at, '')`

// TaskLink is a reference, independent of whether one request needs to
// wait for another. A follow-up can be started immediately or after delivery.
type TaskLink struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Original bool   `json:"original"`
}

func (l TaskLink) Label() string {
	if l.Original {
		return "Original"
	}
	return "Follow-up"
}

// A board refresh used to issue four queries per parent plus one for each
// child. Read each collection once and attach records by their stable IDs.
// The single-task path uses the same queries with a parent filter.
func (s *Store) loadTasks(parents []Parent, subset string, cardsOnly bool) ([]Task, error) {
	tasks := make([]Task, len(parents))
	if len(tasks) == 0 {
		return tasks, nil
	}
	index := make(map[string]*Task, len(parents))
	for i, p := range parents {
		tasks[i].Parent = p
		index[p.ID] = &tasks[i]
	}
	where := ""
	var args []any
	if len(parents) == 1 {
		where = " WHERE parent_id=?"
		args = []any{parents[0].ID}
	} else if subset != "" {
		where = " WHERE parent_id IN (SELECT value FROM json_each(?))"
		args = []any{subset}
	}
	read := func(query, order string, scan func(*sql.Rows) error) error {
		rows, err := s.db.Query(query+where+order, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := read(`SELECT parent_id,batch_id,position,size,success FROM task_batches`, "", func(rows *sql.Rows) error {
		var id string
		var info BatchPosition
		if err := rows.Scan(&id, &info.ID, &info.Position, &info.Size, &info.Success); err != nil {
			return err
		}
		if t := index[id]; t != nil {
			t.Batch = &info
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(`SELECT parent_id,id,prompt,status,original FROM (
		SELECT f.id AS parent_id,p.id,p.prompt,p.status,1 AS original,p.created_at FROM parents f JOIN parents p ON p.id=f.follow_up_to
		UNION ALL SELECT follow_up_to,id,prompt,status,0,created_at FROM parents WHERE follow_up_to IS NOT NULL)`,
		" ORDER BY original DESC,created_at DESC,id", func(rows *sql.Rows) error {
			var id string
			var link TaskLink
			if err := rows.Scan(&id, &link.ID, &link.Title, &link.Status, &link.Original); err != nil {
				return err
			}
			link.Title, _, _ = strings.Cut(strings.TrimSpace(link.Title), "\n")
			if t := index[id]; t != nil {
				t.Related = append(t.Related, link)
			}
			return nil
		}); err != nil {
		return nil, err
	}
	if err := read(`SELECT d.parent_id,p.id,p.prompt,p.status,p.needs_input FROM task_dependencies d JOIN parents p ON p.id=d.required_id`,
		" ORDER BY parent_id,p.created_at,p.id", func(rows *sql.Rows) error {
			var id string
			var p Prerequisite
			if err := rows.Scan(&id, &p.ID, &p.Title, &p.Status, &p.NeedsInput); err != nil {
				return err
			}
			p.Title, _, _ = strings.Cut(strings.TrimSpace(p.Title), "\n")
			if t := index[id]; t != nil {
				t.Prerequisites = append(t.Prerequisites, p)
			}
			return nil
		}); err != nil {
		return nil, err
	}
	if err := read("SELECT "+subtaskCols+" FROM subtasks", " ORDER BY parent_id,created_at,rowid", func(rows *sql.Rows) error {
		sub, err := scanSubtask(rows)
		if t := index[sub.ParentID]; err == nil && t != nil {
			t.Subtasks = append(t.Subtasks, sub)
		}
		return err
	}); err != nil {
		return nil, err
	}
	// Take pointers only after the subtask slices have stopped growing.
	children := map[string]*Subtask{}
	for _, t := range tasks {
		for i := range t.Subtasks {
			sub := &t.Subtasks[i]
			children[sub.ID] = sub
		}
	}
	fields := phaseCols
	if cardsOnly {
		// Card progress uses phase names and status, never raw logs.
		fields = `id,parent_id,IFNULL(subtask_id,''),phase,status,'',IFNULL(commit_id,''),'',NULL,started_at,IFNULL(finished_at,'')`
	}
	if err := read("SELECT "+fields+" FROM phase_attempts", " ORDER BY parent_id,subtask_id,started_at,rowid", func(rows *sql.Rows) error {
		p, err := scanPhase(rows)
		if err != nil {
			return err
		}
		if p.SubtaskID != "" {
			if sub := children[p.SubtaskID]; sub != nil {
				sub.Phases = append(sub.Phases, p)
			}
		} else if t := index[p.ParentID]; t != nil {
			t.Phases = append(t.Phases, p)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(`SELECT id,parent_id,kind,text,hash,IFNULL(command,'') FROM criteria`, " ORDER BY parent_id,kind,rowid", func(rows *sql.Rows) error {
		var c Criterion
		if err := rows.Scan(&c.ID, &c.ParentID, &c.Kind, &c.Text, &c.Hash, &c.Command); err != nil {
			return err
		}
		if t := index[c.ParentID]; t != nil {
			t.Criteria = append(t.Criteria, c)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if len(children) > 0 {
		if err := read(`SELECT parent_id,subtask_id,depends_on FROM dependencies JOIN subtasks ON subtasks.id=dependencies.subtask_id`, "", func(rows *sql.Rows) error {
			var id string
			var d Dependency
			if err := rows.Scan(&id, &d.SubtaskID, &d.DependsOn); err != nil {
				return err
			}
			if t := index[id]; t != nil {
				t.Dependencies = append(t.Dependencies, d)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if err := read("SELECT "+reviewCols+" FROM review_links", " ORDER BY updated_at DESC,rowid DESC", func(rows *sql.Rows) error {
		id, pr, err := scanReview(rows)
		if err != nil {
			return err
		}
		if t := index[id]; t != nil {
			if sub := children[pr.ManagedID]; sub != nil && sub.ParentID == id {
				pr.Part = sub.Key
			}
			t.Reviews = append(t.Reviews, pr)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read("SELECT "+publicationCols+" FROM publications", " ORDER BY parent_id,rowid", func(rows *sql.Rows) error {
		pub, err := scanPublication(rows)
		if err != nil {
			return err
		}
		if t := index[pub.ParentID]; t != nil {
			t.Publications = append(t.Publications, pub)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if cardsOnly {
		return tasks, nil
	}
	usage, err := s.taskUsage()
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		tasks[i].ModelTokens = usage[tasks[i].ID]
		tasks[i].includePhaseTokens()
	}
	return tasks, nil
}
