package store

import (
	"errors"
	"fmt"
	"testing"
)

func TestLocalRevisionRacesApproval(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for i := range 12 {
		id := fmt.Sprint("change", i)
		if err := first.InsertParent(Parent{ID: id, Status: "running", TargetBranch: "main", Mode: "vibing", Prompt: "Add email settings"}); err != nil {
			t.Fatal(err)
		}
		if err := first.SetCandidate(id, "version"); err != nil {
			t.Fatal(err)
		}
		if err := first.ReadyToMerge(id, "", false); err != nil {
			t.Fatal(err)
		}
		snap, err := first.TaskSnapshot(id)
		if err != nil {
			t.Fatal(err)
		}
		d := snap.Inbox()[0]
		start := make(chan struct{})
		finish := make(chan error, 2)
		go func() { <-start; finish <- first.ApproveMerge(d) }()
		go func() { <-start; finish <- second.RequestLocalRevision(d, "Keep daily too.") }()
		close(start)
		a, b := <-finish, <-finish
		if a != nil && !errors.Is(a, ErrDiscussionChanged) || b != nil && !errors.Is(b, ErrDiscussionChanged) || (a == nil) == (b == nil) {
			t.Fatal(a, b)
		}
		after, err := first.TaskSnapshot(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Inbox()) != 0 || after.Tasks[0].MergeRequested == after.Tasks[0].Revising {
			t.Fatal(after)
		}
	}
}
