package store

import (
	"slices"
	"testing"
)

func TestQueueShowsOnlyReadyLocalMergesInWorkerOrder(t *testing.T) {
	st, err := Open(t.TempDir())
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
	for _, id := range []string{"split", "one", "two", "approval", "later"} {
		status := "queued"
		if id == "later" {
			status = "backlog"
		}
		must(st.InsertParent(Parent{ID: id, TargetBranch: "main", Prompt: "Request " + id, Status: status}))
	}
	must(st.SaveRouting("split", "", "", []Subtask{
		{ID: "api", Key: "api"}, {ID: "design", Key: "design"},
		{ID: "web", Key: "web", DependsOn: []string{"design", "api"}},
		{ID: "test", Key: "test", DependsOn: []string{"api"}},
		{ID: "help", Key: "help"},
	}))
	must(st.ReadyToMerge("one", "", true))
	must(st.ReadyToMerge("split", "api", false))
	must(st.ReadyToMerge("split", "help", true))
	must(st.ReadyToMerge("two", "", true))
	must(st.ReadyToMerge("approval", "", false))
	shot, err := st.Snapshot()
	must(err)
	q := shot.DeliveryQueue()
	if len(q) != 8 {
		t.Fatalf("wanted eight unfinished items: %+v", q)
	}
	for i, id := range []string{"one", "help", "two", "api", "approval"} {
		if q[i].WorkID() != id || (i < 3 && q[i].Position != i+1) || (i >= 3 && (q[i].Position != 0 || q[i].DecisionID == "")) {
			t.Fatalf("wrong order at %d: %+v", i, q)
		}
	}
	parent, child, err := st.NextLanding(nil)
	must(err)
	if parent != q[0].ParentID || child != q[0].SubtaskID {
		t.Fatalf("worker %s/%s, projection %+v", parent, child, q)
	}
	if !slices.Equal(q[3].Unblocks, []string{"test"}) || !slices.Equal(q[3].Dependents, []string{"test", "web"}) {
		t.Fatal(q[3])
	}
	d := shot.Inbox()[0]
	if d.ID != q[3].DecisionID || d.Impact() != "After merge · 1 can continue · test" {
		t.Fatal(d)
	}
	if web := slices.IndexFunc(q, func(r DeliveryItem) bool { return r.WorkID() == "web" }); web < 0 || !slices.Equal(q[web].WaitingOn, []string{"api", "design"}) {
		t.Fatal(q)
	}
}

func TestDeliveryQueueShowsReservationsAndHostedDecisions(t *testing.T) {
	s := Snapshot{Tasks: []Task{
		{Parent: Parent{ID: "local", Status: "merge_pending", TargetBranch: "main", MergeRequested: true}},
		{Parent: Parent{ID: "wait", Prompt: "Active", Status: "merge_pending", TargetBranch: "main", MergeRequested: true}},
		{Parent: Parent{ID: "elsewhere", Status: "merge_pending", TargetBranch: "other", MergeRequested: true}},
		{Parent: Parent{ID: "hosted", Delivery: DeliverGitHub, Project: "o/p", TargetBranch: "main", Status: "review"},
			Publications: []Publication{{ParentID: "hosted", WorkID: "hosted", State: "ready", Title: "Publish this"}}},
	}, Merges: []MergeAttempt{{ParentID: "wait", Branch: "main", Status: "open"}}}
	q := s.DeliveryQueue()
	if len(q) != 4 || q[0].WorkID() != "elsewhere" || q[1].Status != "Finishing" || q[2].Status != "Publish PR" || q[2].DecisionID == "" || q[3].Position != 0 || q[3].Detail() != "Waiting for Active" {
		t.Fatal(q)
	}
}

func TestCorrectiveTaskHoldsOnlyItsOwnDelivery(t *testing.T) {
	s := Snapshot{Tasks: []Task{{Parent: Parent{ID: "parent", Status: "running"}, Subtasks: []Subtask{
		{ID: "web", Key: "web", Status: "merge_pending", Held: true},
		{ID: "api", Key: "repair-api", Status: "merge_pending", Corrective: true},
		{ID: "old", Key: "old-repair", Status: "complete", Corrective: true},
	}}}}
	q := s.DeliveryQueue()
	if len(q) != 2 || q[1].Detail() != "Waiting for repair-api" || !slices.Equal(q[0].Unblocks, []string{"web"}) {
		t.Fatal(q)
	}
}
