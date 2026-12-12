package bot

import (
	"slices"
	"strings"
	"testing"

	"vibeq/internal/config"
)

func TestBotRevisionRequiresGrantScopeAndVersion(t *testing.T) {
	repo := fixture(t)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Commands.Rework = []string{"sh", "-ec", `test "$VIBEQ_REVISION" = "Add a title"
echo title > heading
echo 'VIBEQ_SUMMARY=Added a title.'`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	o := Options{Repo: repo, Name: "Assistant", Mode: config.Vibing, Allow: []string{"submit", "reply"}, PerChat: true}
	a := connect(t, o)
	a.chat = strings.Repeat("a", 64)
	id := a.send("card", "Write a note")
	a.run()
	d := a.get(id).Decisions[0]
	call := args{"task_id": id, "decision_id": d.ID, "revision": d.Revision, "message": "Add a title"}
	a.reject("request_changes", call)
	o.Allow = []string{"revise", "history"}
	b := connect(t, o)
	b.chat = strings.Repeat("b", 64)
	b.reject("request_changes", call)
	b.chat = a.chat
	if tools := b.get(id).Decisions[0].Tools; !slices.Equal(tools, []string{"vibeq_request_changes"}) {
		t.Fatal(tools)
	}
	b.reject("request_changes", args{"task_id": id, "decision_id": d.ID, "revision": "OLD", "message": "Add a title"})
	b.call("request_changes", call, nil)
	b.reject("request_changes", call)
	a.run()
	next := b.get(id)
	if len(next.Decisions) != 1 || next.Decisions[0].Revision == d.Revision || next.Request.Status != "merge_pending" || !slices.Equal(next.Outcome, []string{"Added a title."}) {
		t.Fatal(next)
	}
	b.reject("merge", args{"task_id": id, "decision_id": next.Decisions[0].ID, "revision": next.Decisions[0].Revision})
	var page historyResult
	b.call("history", args{"task_id": id, "text": "Add a title"}, &page)
	if len(page.Discussions) != 1 || len(page.Discussions[0].Messages) != 2 || page.Discussions[0].Messages[0].Actor != "Assistant" {
		t.Fatal(page)
	}
	b.chat = strings.Repeat("b", 64)
	b.reject("history", args{"reference": page.Discussions[0].Reference, "task_id": id})
}
