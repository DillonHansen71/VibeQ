package store

import (
	"testing"
)

func TestFailedLastBatchCardRollsBackLinksEventsOwnershipAndKey(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	scope := Hash("a")
	card := func(id string) Parent {
		return Parent{ID: id, Prompt: id, TargetBranch: "main", Status: "queued", Requester: "Planner", BotScope: scope}
	}
	items := []BatchEntry{{Task: card("one")}, {Task: card("two"), After: []string{"one"}}, {Task: card("three"), After: []string{"not-there"}}}
	if _, err := st.SubmitBatch(items, "key", "digest"); err == nil {
		t.Fatal("accepted missing prerequisite")
	}
	for _, table := range []string{"parents", "task_delegations", "activity_events", "task_dependencies", "task_batches"} {
		var n int
		if err := st.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	items[2].After = []string{"two"}
	receipt, err := st.SubmitBatch(items, "key", "digest2")
	if err != nil || len(receipt.Tasks) != 3 {
		t.Fatal(err, receipt)
	}
	for _, id := range receipt.Tasks {
		if yes, err := st.OwnsTask(t.Context(), scope, id); err != nil || !yes {
			t.Fatal(id, err)
		}
	}
}
