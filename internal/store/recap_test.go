package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRecapFoldsActivityAndOnlyAcknowledgesDisplayedEvents(t *testing.T) {
	repo := t.TempDir()
	st, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func() Recap {
		t.Helper()
		pos, err := st.ReadingPosition()
		must(err)
		got, err := st.RecapAfter(pos.Seen)
		must(err)
		return got
	}
	if got := read(); len(got.Updates) != 0 || got.Cursor != 0 {
		t.Fatal(got)
	}
	must(st.InsertParent(Parent{ID: "old", Status: "backlog", Prompt: "Earlier"}))
	before := read()
	must(st.MarkSeen(before.Cursor))
	must(st.InsertParent(Parent{ID: "first", Status: "running", TargetBranch: "main", Prompt: "New note\nPRIVATE", Requester: "Grok Bot", CandidateCommit: "first-edit"}))
	phase, err := st.BeginPhase("first", "check", "")
	must(err)
	must(st.FinishPhase(phase, "failed", "abc", "PRIVATE LOG", "", nil))
	must(st.SetStatus("first", "merge_pending"))
	must(st.InsertParent(Parent{ID: "delivered", Status: "running", Prompt: "Weekly"}))
	must(st.SetStatus("delivered", "complete"))
	must(st.InsertParent(Parent{ID: "waiting", Status: "queued", Prompt: "Later"}))
	shown := read()
	if len(shown.Updates) != 3 || shown.Finished != 1 || shown.Decisions != 1 || shown.After != before.Cursor {
		t.Fatalf("unexpected %+v", shown)
	}
	first := shown.Updates[0]
	if first.Title != "New note" || first.Count != 4 || first.Failed != 1 || len(first.Decisions) != 1 || first.Requester != "Grok Bot" || first.Branch != "main" || !strings.Contains(first.Highlight(), "merge") || first.Last.Status != "merge_pending" {
		t.Fatal(first)
	}
	if got := shown.Updates[1]; got.ID != "delivered" || !got.Finished || got.Highlight() != "Merged locally" {
		t.Fatal(got)
	}
	if got := shown.Updates[2]; got.ID != "waiting" || got.Finished || got.Highlight() != "Queued" {
		t.Fatal(got)
	}
	data, err := json.Marshal(shown)
	must(err)
	if strings.Contains(string(data), "PRIVATE") {
		t.Fatal(string(data))
	}
	if n := read(); n.Cursor != shown.Cursor || len(n.Updates) != 3 {
		t.Fatal(n)
	}
	other, err := Open(repo)
	must(err)
	defer other.Close()
	must(other.SetStatus("waiting", "running"))
	must(st.MarkSeen(shown.Cursor))
	must(st.MarkSeen(before.Cursor))
	fresh := read()
	if len(fresh.Updates) != 1 || fresh.Updates[0].ID != "waiting" || fresh.Updates[0].Count != 1 || fresh.After != shown.Cursor || fresh.Cursor <= fresh.After {
		t.Fatal(fresh)
	}
	if err := st.MarkSeen(fresh.Cursor + 1); err == nil {
		t.Fatal("acknowledged a future event")
	}
	if err := st.MarkSeen(-1); err == nil {
		t.Fatal("acknowledged negative position")
	}
	if pos, err := other.ReadingPosition(); err != nil || pos.Seen != shown.Cursor || pos.Latest != fresh.Cursor || pos.SeenAt == "" {
		t.Fatal(pos, err)
	}
	all, err := other.RecapAfter(0)
	must(err)
	if len(all.Updates) != 4 || all.Decisions != 1 {
		t.Fatal(all)
	}
	must(other.MarkSeen(fresh.Cursor))
	if got := read(); len(got.Updates) != 0 {
		t.Fatal(got)
	}
	snap, err := st.Snapshot()
	must(err)
	if len(snap.Inbox()) != 1 {
		t.Fatal("recap hid a decision")
	}
}
