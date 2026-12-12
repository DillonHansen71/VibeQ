package engine

import (
	"testing"

	"vibeq/internal/store"
)

func TestPendingRevisionsIncludePrivateFixAndOpenParts(t *testing.T) {
	snap := store.Snapshot{Tasks: []store.Task{
		{Parent: store.Parent{ID: "a", Status: "merge_pending", BaseCommit: "initial", CandidateCommit: "original"}},
		{Parent: store.Parent{ID: "b", Project: "ORG/Tools", Delivery: store.DeliverReview, Status: "published"},
			Subtasks: []store.Subtask{
				{ID: "one", Key: "editor", Status: "review", Profile: "writer"},
				{ID: "two", Key: "docs", Status: "review", CandidateCommit: "older"},
				{ID: "three", Status: "review", CandidateCommit: "outdated"},
				{ID: "four", Status: "review", CandidateCommit: "done"},
				{ID: "five", Status: "review", CandidateCommit: "closed"},
			},
			Publications: []store.Publication{
				{WorkID: "one", URL: "/pull/1", BaseCommit: "remote", Candidate: "published", State: "watching"},
				{WorkID: "two", URL: "/pull/2", BaseCommit: "remote2", Candidate: "revised", PublishedCommit: "older", State: "ready"},
				{WorkID: "three", State: "changed"},
				{WorkID: "four", State: "verifying"},
				{WorkID: "five", State: "closed"},
			},
		},
		{Parent: store.Parent{ID: "c", Status: "running"},
			Subtasks: []store.Subtask{
				{ID: "finished", Status: "complete", CandidateCommit: "old"},
				{ID: "waiting", Status: "queued"},
				{ID: "ready", Status: "merge_pending", BaseCommit: "initial", CandidateCommit: "ready"},
			},
		},
	}, Inputs: []store.InputRequest{{ParentID: "a", Status: "open", BlockedTransition: "conflict_fix", Conflict: &store.ConflictInfo{Candidate: "original", Target: "updated", Resolution: "fix"}}}}
	got, partial := pendingChanges(snap)
	if len(got) != 4 || partial != 1 || !got[0].Fix || got[0].Base != "updated" || got[0].Commit != "fix" ||
		got[1].Part != "editor" || got[1].Assistant != "writer" || got[1].ReviewURL != "/pull/1" || got[1].project != "org/tools" ||
		got[2].Commit != "revised" || got[2].Base != "remote2" || got[3].PartID != "ready" {
		t.Fatalf("pending edits %+v incomplete %d", got, partial)
	}
	snap.Inputs[0].Conflict.Candidate = "expired"
	got, _ = pendingChanges(snap)
	if got[0].Fix || got[0].Commit != "original" {
		t.Fatalf("stale resolution %+v", got[0])
	}
}
