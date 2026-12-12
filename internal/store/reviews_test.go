package store

import (
	"errors"
	"testing"

	"vibeq/internal/github"
)

func TestGitHubObservationPreservesReportAndLocalWork(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const parent = "task"
	const link = "https://github.com/org/repo/pull/12"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.InsertParent(Parent{ID: parent, Status: "backlog", Prompt: "Settings"}))
	must(st.LinkReview(parent, link, "changes"))
	get := func() ReviewLink { t.Helper(); v, err := st.Review(parent, link); must(err); return v }
	local := get()
	data := github.Review{Number: 12, State: "merged", Checks: "passed", Title: "Remember preference"}
	must(st.SaveObservation(parent, local, data, nil))
	success := get()
	if success.State != "changes" || success.GitHub.State != "merged" || success.SyncedAt == "" {
		t.Fatal(success)
	}
	if err := st.SaveObservation(parent, local, github.Review{}, errors.New("old error")); !errors.Is(err, ErrReviewChanged) {
		t.Fatal(err)
	}
	must(st.SaveObservation(parent, success, data, nil))
	same := get()
	if same.UpdatedAt != success.UpdatedAt || same.SyncedAt == success.SyncedAt {
		t.Fatal("unchanged refresh should not move history", same, success)
	}
	must(st.SaveObservation(parent, same, github.Review{}, errors.New("offline")))
	offline := get()
	if offline.GitHub.State != "merged" || offline.Label() != "Last known · GitHub #12 · merged · checks passed" || offline.SyncedAt != same.SyncedAt {
		t.Fatal(offline)
	}
	snap, err := st.Snapshot()
	must(err)
	if snap.Tasks[0].Status != "backlog" || snap.Tasks[0].Reviews[0].SyncError != "offline" {
		t.Fatal(snap)
	}
	must(st.EditReview(parent, offline, "remove"))
	if err := st.SaveObservation(parent, offline, data, nil); !errors.Is(err, ErrReviewChanged) {
		t.Fatal(err)
	}
}
