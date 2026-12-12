package store

import (
	"errors"
	"testing"
)

func TestConflictProposalBoundToAllThreeRevisions(t *testing.T) {
	repo := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := Open(repo)
	must(err)
	must(st.InsertParent(Parent{ID: "task", Status: "merge_pending", Prompt: "B", TargetBranch: "main", BaseCommit: "base", CandidateCommit: "candidate", MergeRequested: true}))
	c := ConflictInfo{Base: "base", Candidate: "candidate", Target: "tip", Paths: []string{"notes"}}
	must(st.OpenConflict("task", "", c, true, "overlap"))
	if _, ok, err := st.NextFix([]string{"task"}); err != nil || ok {
		t.Fatal("ignored busy worker")
	}
	if _, ok, err := st.NextDiscussion(nil); err != nil || ok {
		t.Fatal("queued a competing chat")
	}
	if err := st.ResolveRetry("task"); err == nil {
		t.Fatal("retried a pending fix")
	}
	must(st.Close())
	st, err = Open(repo)
	must(err)
	defer st.Close()
	prepare := func(sha string) InputRequest {
		t.Helper()
		pending, ok, err := st.NextFix(nil)
		must(err)
		if !ok || pending.Conflict.Resolution != "" {
			t.Fatal(pending)
		}
		got := *pending.Conflict
		got.Resolution = sha
		must(st.FinishFix(pending, got, "Keep both", "ok"))
		if err := st.FinishFix(pending, got, "stale", "ok"); !errors.Is(err, ErrDiscussionChanged) {
			t.Fatal("stale finish", err)
		}
		snap, err := st.TaskSnapshot("task")
		must(err)
		if ds := snap.Inbox(); len(ds) != 1 || ds[0].Action != "apply_fix" || ds[0].Candidate != sha || ds[0].TargetCommit != got.Target {
			t.Fatal(ds)
		}
		return snap.Inputs[0]
	}
	old := prepare("one")
	must(st.Reply(old, "Keep the second option first"))
	if err := st.AcceptDecision(old); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("concurrent decision accepted", err)
	}
	next := prepare("two")
	if err := st.AcceptDecision(old); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("stale proposal accepted", err)
	}
	if err := st.ResolveRetry("task"); err == nil {
		t.Fatal("bypassed approval")
	}
	forged := next
	altered := *forged.Conflict
	altered.Resolution = "other"
	forged.Conflict = &altered
	if err := st.AcceptDecision(forged); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("another proposal accepted", err)
	}
	if err := st.Answer(next, Turn{Role: "assistant", Action: "apply_fix"}, true); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("chat approved a repair")
	}
	must(st.AcceptDecision(next))
	if err := st.AcceptDecision(next); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("double approval", err)
	}
	accepted, ok, err := st.ApprovedFix("task", "")
	must(err)
	if !ok || accepted.Conflict.Resolution != "two" {
		t.Fatal(accepted)
	}
	if p, _, err := st.NextLanding(nil); err != nil || p != "task" {
		t.Fatal(p, err)
	}
	must(st.InvalidateFix(accepted, "base", "candidate", "later", "That version changed"))
	if p, _, err := st.NextLanding(nil); err != nil || p != "" {
		t.Fatal("stale fix runnable", p, err)
	}
	questions, err := st.ListOpenInputs()
	must(err)
	if len(questions) != 1 || questions[0].Conflict.Resolution != "" || questions[0].Conflict.Target != "later" {
		t.Fatal(questions)
	}
	if err := st.AcceptDecision(next); !errors.Is(err, ErrDiscussionChanged) {
		t.Fatal("accepted old fix after invalidation")
	}
	must(st.RequestFix(questions[0], ""))
	fresh := prepare("three")
	must(st.AcceptDecision(fresh))
}
