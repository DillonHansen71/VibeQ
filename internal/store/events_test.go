package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"vibeq/internal/github"
)

func TestEventsDurablePageAndRollback(t *testing.T) {
	repo := t.TempDir()
	st, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	parent := Parent{ID: "a", Status: "queued", Requester: "bot", Prompt: "private prompt", TargetBranch: "main"}
	id, err := st.SubmitParent(parent, "key", "hash")
	must(err)
	if id != "a" {
		t.Fatal(id)
	}
	_, err = st.SubmitParent(parent, "key", "hash")
	must(err)
	must(st.InsertParent(Parent{ID: "b", Requester: "other", Prompt: "private prompt", Status: "backlog"}))
	must(st.SetStatus("a", "running"))
	phase, err := st.BeginPhase("a", "work", "")
	must(err)
	must(st.FinishPhase(phase, "passed", "head", "private output", "", nil))
	tx, err := st.db.Begin()
	must(err)
	_, err = tx.Exec("UPDATE parents SET status='complete' WHERE id='a'")
	must(err)
	must(tx.Rollback())
	must(st.Close())
	st, err = Open(repo)
	must(err)
	defer st.Close()
	var statuses []string
	query := EventQuery{Requester: "bot", Limit: 2}
	var events []Event
	for {
		page, err := st.Events(t.Context(), query)
		must(err)
		if len(page.Events) != 2 || page.Cursor <= query.After {
			t.Fatal(page)
		}
		for _, e := range page.Events {
			if e.Task != "a" {
				t.Fatal("unrelated task", e)
			}
			if _, err := time.Parse(TimeLayout, e.At); err != nil {
				t.Fatal(err)
			}
			statuses = append(statuses, e.Kind+" "+e.Status)
			events = append(events, e)
		}
		query.After = page.Cursor
		if !page.HasMore {
			break
		}
	}
	if !slices.Equal(statuses, []string{"task queued", "task running", "phase running", "phase passed"}) {
		t.Fatal(statuses)
	}
	if b, err := json.Marshal(events); err != nil || strings.Contains(string(b), "private") {
		t.Fatal(string(b), err)
	}
	cursor, err := st.EventCursor()
	must(err)
	if cursor != query.After {
		t.Fatal(cursor, query)
	}
	quiet, err := st.WaitEvents(t.Context(), query, time.Millisecond)
	must(err)
	if quiet.HasMore || quiet.Cursor != query.After || quiet.Events == nil || len(quiet.Events) != 0 {
		t.Fatal(quiet)
	}
	for _, q := range []EventQuery{{After: -1}, {Limit: 501}, {Limit: -2}} {
		if _, err := st.Events(t.Context(), q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}

func TestEventsRefreshNoiseAndWaiting(t *testing.T) {
	repo := t.TempDir()
	r, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.InsertParent(Parent{ID: "p", Status: "review"}))
	url := "https://github.com/team/app/pull/32"
	must(w.LinkReview("p", url, "open"))
	save := func(rev github.Review, err error) {
		t.Helper()
		link, getErr := w.Review("p", url)
		must(getErr)
		must(w.SaveObservation("p", link, rev, err))
	}
	rev := github.Review{Number: 32, State: "open", Checks: "passed", Feedback: []github.Comment{{Body: "private feedback"}}}
	save(rev, nil)
	cursor, err := r.EventCursor()
	must(err)
	save(rev, nil)
	if other, err := r.EventCursor(); err != nil || other != cursor {
		t.Fatal(other, cursor, err)
	}
	ch := make(chan error, 1)
	go func() {
		page, err := r.WaitEvents(t.Context(), EventQuery{Task: "p", After: cursor}, 3*time.Second)
		if err == nil && (len(page.Events) != 1 || page.Events[0].Status != "refresh_failed") {
			err = errors.New("missed failure")
		}
		ch <- err
	}()
	save(github.Review{}, errors.New("private failure"))
	save(github.Review{}, errors.New("private failure"))
	must(<-ch)
	save(rev, nil)
	page, err := r.Events(t.Context(), EventQuery{Task: "p", After: cursor})
	must(err)
	if len(page.Events) != 2 || !strings.Contains(page.Events[1].Label(), "checks passed") {
		t.Fatal(page)
	}
	if b, err := json.Marshal(page); err != nil || strings.Contains(string(b), "private") {
		t.Fatal(string(b), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.WaitEvents(ctx, EventQuery{After: page.Cursor}, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
