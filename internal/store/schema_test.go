package store

import "testing"

func TestSchemaHasLifecycleTables(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for _, name := range []string{
		"parents", "subtasks", "dependencies", "criteria",
		"phase_attempts", "input_requests", "merge_attempts", "branch_queues",
	} {
		if !got[name] {
			t.Errorf("missing table %s", name)
		}
	}
}
