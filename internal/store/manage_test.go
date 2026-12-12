package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestManageQueueOrderingAndRestore(t *testing.T) {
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
	get := func(id string) Parent { t.Helper(); p, err := st.GetParent(id); must(err); return p }
	change := func(id, action, value string) error { return st.Manage(get(id), QueueChange{action, value}) }
	next := func(want string, busy ...string) {
		t.Helper()
		p, ok, err := st.NextActionable(busy)
		must(err)
		if p.ID != want || ok != (want != "") {
			t.Fatalf("wanted %s, got %s (%t)", want, p.ID, ok)
		}
	}
	for i, id := range []string{"older", "normal", "urgent", "waiting", "newest"} {
		must(st.InsertParent(Parent{ID: id, Prompt: id, TargetBranch: "main", Status: "queued", CreatedAt: fmt.Sprintf("2026-12-01T12:00:0%d.000000000Z", i)}))
	}
	first := get("older")
	next("older")
	must(change("older", "priority", "low"))
	next("normal")
	if err := st.Manage(first, QueueChange{Action: "cancel"}); !errors.Is(err, ErrQueueChanged) {
		t.Fatal(err)
	}
	if started, err := st.StartWork(first); err != nil || started {
		t.Fatal(started, err)
	}
	must(change("urgent", "priority", "high"))
	must(change("newest", "priority", "high"))
	next("urgent")
	next("newest", "urgent")
	must(st.SetPrerequisites(get("urgent"), []string{"waiting"}))
	next("newest")
	must(change("newest", "pause", ""))
	next("normal")
	if err := change("waiting", "cancel", ""); err == nil || !strings.Contains(err.Error(), "urgent") {
		t.Fatal(err)
	}
	must(change("urgent", "cancel", ""))
	if err := st.SetPrerequisites(get("normal"), []string{"urgent"}); err == nil {
		t.Fatal("accepted cancelled prerequisite")
	}
	must(change("waiting", "cancel", ""))
	if err := change("urgent", "restore", ""); err == nil {
		t.Fatal("restored with cancelled prerequisite")
	}
	must(change("waiting", "restore", ""))
	must(change("urgent", "restore", ""))
	if p := get("urgent"); p.Status != "backlog" || p.Priority != "high" {
		t.Fatal(p)
	}
	next("older", "normal")
	must(change("newest", "resume", "latest"))
	next("newest")
	p := get("newest")
	if p.BaseCommit != "latest" {
		t.Fatal(p)
	}
	started, err := st.StartWork(p)
	must(err)
	if !started {
		t.Fatal("expected a claim")
	}
	for _, action := range []string{"assign", "priority", "cancel", "pause", "restore", "resume"} {
		if err := change("newest", action, "high"); !errors.Is(err, ErrQueueChanged) {
			t.Fatalf("after claim %s: %v", action, err)
		}
	}
	if err := change("normal", "priority", "critical"); err == nil {
		t.Fatal("invalid priority")
	}
	events, err := st.Events(t.Context(), EventQuery{Task: "newest"})
	must(err)
	var labels []string
	for _, event := range events.Events {
		labels = append(labels, event.Label())
	}
	if got := strings.Join(labels, "/"); got != "Request · queued/Priority · high/Request · paused/Request · queued/Request · running" {
		t.Fatal(got)
	}
}

func TestManagePausingOneCardKeepsItOutOfStartBatch(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var entries []BatchEntry
	for _, id := range []string{"one", "two", "three"} {
		entries = append(entries, BatchEntry{Task: Parent{ID: id, Prompt: id, TargetBranch: "main", Status: "backlog"}})
	}
	batch, err := st.SubmitBatch(entries, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for i, action := range []string{"pause", "cancel"} {
		p, err := st.GetParent(batch.Tasks[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Manage(p, QueueChange{Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := st.StartBatch(batch.ID, "main", "base"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	p, ok, err := st.NextActionable(nil)
	if err != nil || !ok || p.ID != "three" {
		t.Fatal(p, ok, err)
	}
	open, err := st.OpenPrompts("main", "", "")
	if err != nil || len(open) != 2 || open["one"] == "" || open["two"] != "" {
		t.Fatal(open, err)
	}
}

func TestManageRacesWithWorkerAndAnotherOperator(t *testing.T) {
	repo := t.TempDir()
	open := func() *Store {
		t.Helper()
		st, err := Open(repo)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st
	}
	worker, first, second := open(), open(), open()
	for i := range 30 {
		id := fmt.Sprintf("t%d", i)
		if err := worker.InsertParent(Parent{ID: id, Prompt: id, TargetBranch: "main", Status: "queued"}); err != nil {
			t.Fatal(err)
		}
		p, err := worker.GetParent(id)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		done := make(chan error, 3)
		go func() {
			<-start
			ok, err := worker.StartWork(p)
			if err == nil && !ok {
				err = ErrQueueChanged
			}
			done <- err
		}()
		go func() { <-start; done <- first.Manage(p, QueueChange{Action: "pause"}) }()
		go func() { <-start; done <- second.Manage(p, QueueChange{Action: "cancel"}) }()
		close(start)
		won := 0
		for range 3 {
			err := <-done
			if err == nil {
				won++
			} else if !errors.Is(err, ErrQueueChanged) {
				t.Fatal(err)
			}
		}
		if won != 1 {
			t.Fatalf("%d transitions won", won)
		}
		events, err := worker.Events(t.Context(), EventQuery{Task: id})
		if err != nil || len(events.Events) != 2 {
			t.Fatal(events, err)
		}
	}
}
