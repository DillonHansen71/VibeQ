package store

import (
	"fmt"
	"sync"
	"testing"
)

func TestInboxIndependentDecisions(t *testing.T) {
	s := Snapshot{
		Tasks: []Task{
			{Parent: Parent{ID: "p", Status: "running", NeedsInput: true}, Subtasks: []Subtask{
				{ID: "a", Key: "visible", Status: "merge_pending"},
				{ID: "b", Key: "blocked", Status: "merge_pending", NeedsInput: true},
				{ID: "c", Key: "auto", Status: "merge_pending", MergeRequested: true},
				{ID: "d", Key: "held", Status: "merge_pending", Held: true},
			}},
			{Parent: Parent{ID: "solo", Status: "merge_pending", UpdatedAt: "2"}},
		},
		Inputs: []InputRequest{
			{ID: "q", ParentID: "p", SubtaskID: "b", Status: "open", Summary: "merge conflict", CreatedAt: "1"},
			{ID: "pending", ParentID: "p", Status: "open", Discussion: []Turn{{Role: "user"}}},
			{ID: "approved", ParentID: "p", Status: "approved"},
			{ID: "worker", ParentID: "p", Status: "planning"},
		},
	}
	got := s.Inbox()
	if len(got) != 3 || got[0].SubtaskKey != "visible" || got[1].Kind != "conflict" || got[1].SubtaskKey != "blocked" || got[2].ParentID != "solo" {
		t.Fatal(got)
	}
}

func TestConcurrentRequestIDs(t *testing.T) {
	repo := t.TempDir()
	st, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const clients = 8
	var wg sync.WaitGroup
	ids := make(chan string, clients)
	for i := range clients {
		wg.Go(func() {
			client, err := Open(repo)
			if err != nil {
				t.Error(err)
				return
			}
			defer client.Close()
			id, err := client.SubmitParent(Parent{ID: fmt.Sprintf("task-%d", i), Requester: "sender"}, "key", "hash")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	tasks, err := st.ListParents()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("wrong tasks %v %v", tasks, err)
	}
	for id := range ids {
		if id != tasks[0].ID {
			t.Fatalf("got duplicate %s", id)
		}
	}
	if _, err := st.SubmitParent(Parent{ID: "different", Requester: "another sender"}, "key", "other"); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSummaryReportsSkippedAndMissing(t *testing.T) {
	task := Task{Parent: Parent{CandidateCommit: "new", LandingCommit: "landing"}, Phases: []PhaseAttempt{
		{Phase: "model_review", Status: "passed", CommitID: "old"},
		{Phase: "acceptance", Status: "skipped", CommitID: "new"},
		{Phase: "merge_acceptance", Status: "passed", CommitID: "landing"},
	}}
	if s := task.CheckSummary(); s != "Checks · 1 skipped · 1 missing · 1 passed" {
		t.Fatal(s)
	}
}

func TestCheckAndOutcomeAfterReturningToAnEarlierVersion(t *testing.T) {
	task := Task{Parent: Parent{CandidateCommit: "kept"}, Phases: []PhaseAttempt{
		{Phase: "work", Status: "passed", CommitID: "start", Evidence: "VIBEQ_SUMMARY=Original"},
		{Phase: "pr_revision", Status: "passed", CommitID: "kept", Evidence: "VIBEQ_SUMMARY=Two choices"},
		{Phase: "model_review", Status: "passed", CommitID: "kept"},
		{Phase: "acceptance", Status: "passed", CommitID: "kept"},
		{Phase: "pr_revision", Status: "passed", CommitID: "discarded", Evidence: "VIBEQ_SUMMARY=Removed all choices"},
		{Phase: "model_review", Status: "failed", CommitID: "discarded"},
		{Phase: "acceptance", Status: "passed", CommitID: "discarded"},
	}}
	if out := task.Outcomes(); len(out) != 1 || out[0] != "Two choices" {
		t.Fatal(out)
	}
	if task.CheckSummary() != "Checks · 2 passed" {
		t.Fatal(task.Checks())
	}
	task.Phases = append(task.Phases, PhaseAttempt{Phase: "conflict_fix", Status: "passed", CommitID: "fix", Evidence: "VIBEQ_SUMMARY=Approval is still pending"})
	if out := task.Outcomes(); len(out) != 1 || out[0] != "Two choices" {
		t.Fatal(out)
	}
}

func TestTaskIDMergeRecordsOnlyOneApprovalPerChange(t *testing.T) {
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
	must(st.InsertParent(Parent{ID: "one", Status: "merge_pending", CandidateCommit: "abc"}))
	must(st.InsertParent(Parent{ID: "parts", Status: "running"}))
	must(st.SaveRouting("parts", "", "", []Subtask{{ID: "child", Key: "email"}}))
	must(st.SetSubtaskCandidate("child", "def"))
	must(st.ReadyToMerge("parts", "child", false))
	snap, err := st.Snapshot()
	must(err)
	for _, d := range snap.Inbox() {
		if d.SubtaskID == "child" {
			d.ParentID = "one"
			if err := st.ApproveMerge(d); err == nil {
				t.Fatal("accepted wrong parent")
			}
		}
	}
	for _, id := range []string{"one", "child", "one", "child"} {
		must(st.RequestMerge(id))
	}
	page, err := st.Events(t.Context(), EventQuery{})
	must(err)
	var approvals []string
	for _, e := range page.Events {
		if e.Kind == "approval" {
			approvals = append(approvals, e.Task+"/"+e.Subtask+"/"+e.Revision+"/"+e.Source)
		}
	}
	if fmt.Sprint(approvals) != "[one//abc/Local user parts/child/def/Local user]" {
		t.Fatal(approvals)
	}
}
