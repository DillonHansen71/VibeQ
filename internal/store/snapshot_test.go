package store

import (
	"fmt"
	"testing"
)

// A project can accumulate hundreds of completed tasks while only a few
// need attention. Measure the work the TUI repeats on each refresh.
func BenchmarkProjectSnapshot(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := range 500 {
		id := fmt.Sprint(i)
		if err := st.InsertParent(Parent{ID: id, Status: "complete", TargetBranch: "main", Prompt: "Saved task " + id}); err != nil {
			b.Fatal(err)
		}
		for _, name := range []string{"plan", "work", "model_review", "acceptance", "merge_acceptance"} {
			if err := st.RecordPhase(PhaseAttempt{ParentID: id, Phase: name, Status: "passed", Evidence: "Recorded task phase."}); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ResetTimer()
	for b.Loop() {
		snap, err := st.Snapshot()
		if err != nil || len(snap.Tasks) != 500 {
			b.Fatal(err)
		}
		_ = snap.Inbox()
	}
}

func TestUpgradeKeepsExistingTasksAndSupportsNewClients(t *testing.T) {
	repo := t.TempDir()
	st, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		if err := st.InsertParent(Parent{ID: id, Prompt: "Original " + id, TargetBranch: "main", Status: "merge_pending"}); err != nil {
			t.Fatal(err)
		}
	}
	// Recreate the previous schema, including two rows without request IDs.
	for _, stmt := range []string{
		"DROP TABLE review_links",
		"DROP INDEX request_keys",
		"ALTER TABLE parents DROP COLUMN request_key",
		"ALTER TABLE parents DROP COLUMN request_hash",
		"ALTER TABLE parents DROP COLUMN requester",
	} {
		if _, err := st.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	snap, err := st.Snapshot()
	if err != nil || len(snap.Tasks) != 2 || len(snap.Inbox()) != 2 || snap.Tasks[0].Requester != "" {
		t.Fatalf("legacy snapshot: %+v %v", snap, err)
	}
	if err := st.LinkReview("one", "https://example.org/reviews/1", "open"); err != nil {
		t.Fatal(err)
	}
	if id, err := st.SubmitParent(Parent{ID: "new", Requester: "Bot"}, "key", "hash"); err != nil || id != "new" {
		t.Fatal(id, err)
	}
	if id, err := st.SubmitParent(Parent{ID: "duplicate", Requester: "Bot"}, "key", "hash"); err != nil || id != "new" {
		t.Fatal(id, err)
	}
}

func TestStaleReviewEditorPreservesNewReport(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InsertParent(Parent{ID: "task", Status: "backlog"}); err != nil {
		t.Fatal(err)
	}
	const link = "https://example.org/team/pulls/42"
	if err := st.LinkReview("task", link, "open"); err != nil {
		t.Fatal(err)
	}
	snap, err := st.TaskSnapshot("task")
	if err != nil || len(snap.Tasks[0].Reviews) != 1 {
		t.Fatal(err)
	}
	old := snap.Tasks[0].Reviews[0]
	if err := st.LinkReview("task", link, "approved"); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []string{"closed", "remove"} {
		if err := st.EditReview("task", old, choice); err == nil {
			t.Fatal("stale editor accepted", choice)
		}
	}
	snap, err = st.TaskSnapshot("task")
	if err != nil || len(snap.Tasks[0].Reviews) != 1 || snap.Tasks[0].Reviews[0].State != "approved" || snap.Tasks[0].Status != "backlog" {
		t.Fatal(snap, err)
	}
}
