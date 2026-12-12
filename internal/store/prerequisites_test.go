package store

import (
	"errors"
	"strings"
	"testing"
)

func TestDependencyUpdatesAreAtomicEvenAfterTheDispatcherChoosesATask(t *testing.T) {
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
	for _, p := range []Parent{
		{ID: "a", Status: "queued", TargetBranch: "main"},
		{ID: "b", Status: "backlog", TargetBranch: "main"},
		{ID: "c", Status: "backlog", TargetBranch: "main"},
		{ID: "release", Status: "backlog", TargetBranch: "release"},
		{ID: "github", Status: "backlog", TargetBranch: "main", Delivery: DeliverReview, Project: "owner/project"},
	} {
		p.Prompt = "Request " + p.ID
		must(st.InsertParent(p))
	}
	get := func(id string) Parent { p, err := st.GetParent(id); must(err); return p }
	a, ok, err := st.NextActionable(nil)
	if err != nil || !ok || a.ID != "a" {
		t.Fatal(a, ok, err)
	}
	must(st.SetPrerequisites(a, []string{"b", "b"}))
	must(st.SetPrerequisites(get("b"), []string{"c"}))
	if started, err := st.StartWork(a); err != nil || started {
		t.Fatal("worker started stale selection", err)
	}
	if err := st.SetPrerequisites(a, nil); !errors.Is(err, ErrPrerequisitesChanged) {
		t.Fatal(err)
	}
	if err := st.SetPrerequisites(get("c"), []string{"a"}); err == nil || !strings.Contains(err.Error(), "wait for each other") {
		t.Fatal(err)
	}
	for _, bad := range []string{"unknown", "a", "release", "github"} {
		if err := st.SetPrerequisites(get("a"), []string{"c", bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	got, err := st.TaskSnapshot("a")
	must(err)
	if deps := got.Tasks[0].Prerequisites; len(deps) != 1 || deps[0].ID != "b" || deps[0].Status != "backlog" {
		t.Fatal(deps)
	}
	if p, ok, err := st.NextActionable(nil); err != nil || ok {
		t.Fatal(p, err)
	}
	must(st.SetPrerequisites(get("a"), nil))
	p, ok, err := st.NextActionable(nil)
	if err != nil || !ok || p.ID != "a" {
		t.Fatal(p, ok, err)
	}
	if started, err := st.StartWork(p); err != nil || !started {
		t.Fatal(err)
	}
	if err := st.SetPrerequisites(get("a"), []string{"b"}); !errors.Is(err, ErrPrerequisitesChanged) {
		t.Fatal("edited in-flight change", err)
	}
	events, err := st.Events(t.Context(), EventQuery{Task: "a"})
	must(err)
	var statuses []string
	for _, e := range events.Events {
		if e.Kind == "dependency" {
			statuses = append(statuses, e.Status)
		}
	}
	if strings.Join(statuses, " ") != "linked removed" {
		t.Fatal(events)
	}
}
