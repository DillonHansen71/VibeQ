package bot

import (
	"slices"
	"strings"
	"testing"

	"vibeq/internal/store"
)

func TestDiscussionSearchRequiresGrantAndChat(t *testing.T) {
	repo := fixture(t)
	o := Options{Repo: repo, Name: "Grok Bot", Allow: []string{"submit", "reply"}, PerChat: true}
	a := connect(t, o)
	a.chat = strings.Repeat("a", 64)
	task := a.send("one", "Save a note")
	a.run()
	plan := a.oneDecision(task)
	a.call("reply", args{"task_id": task, "decision_id": plan.ID, "message": "Keep DAILY for existing users."}, nil)
	a.run()
	a.reject("history", args{})
	if slices.Contains(a.toolNames(), "vibeq_history") {
		t.Fatal("unexpected history permission")
	}
	o.Allow = []string{"history"}
	reader := connect(t, o)
	reader.chat = a.chat
	var page historyResult
	reader.call("history", args{"text": "daily"}, &page)
	if len(page.Discussions) != 1 || page.Discussions[0].Reference <= 0 || page.Discussions[0].Task != task || len(page.Discussions[0].Messages) != 3 {
		t.Fatal(page)
	}
	ref := page.Discussions[0].Reference
	reader.reject("approve", args{"task_id": task, "decision_id": plan.ID})
	other := reader
	other.chat = strings.Repeat("b", 64)
	other.reject("history", args{"task_id": task})
	var hidden historyResult
	other.call("history", args{"reference": ref}, &hidden)
	if len(hidden.Discussions) > 0 {
		t.Fatal("cross-chat leak")
	}
	in, err := a.s.st.ListOpenInputs()
	if err != nil || len(in) != 1 {
		t.Fatal(err, in)
	}
	if err := a.s.st.WithActor("").AcceptDecision(in[0]); err != nil {
		t.Fatal(err)
	}
	newer := reader.call("history", args{"reference": ref}, &page)
	if !strings.Contains(newer, "I agree") || page.Discussions[0].Status != "resolved" {
		t.Fatal(newer)
	}
	second := a.send("two", "Add help")
	a.run()
	var recent historyResult
	reader.call("history", args{"limit": 1}, &recent)
	if len(recent.Discussions) != 1 || recent.Discussions[0].Task != second || recent.NextBefore <= ref {
		t.Fatal(recent)
	}
	var older historyResult
	reader.call("history", args{"limit": 1, "before": recent.NextBefore}, &older)
	if len(older.Discussions) != 1 || older.Discussions[0].Task != task || older.NextBefore != 0 {
		t.Fatal(older)
	}
	reader.reject("history", args{"limit": 55})
	reader.reject("history", args{"before": 4, "reference": 1})
	reader.reject("history", args{"text": "\x00"})

	// Changing the approval ID for a revised repair never breaks a prior
	// read-only reference or exposes diagnostic evidence.
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	inputs, err := st.ListOpenInputs()
	if err != nil || len(inputs) != 1 || inputs[0].ParentID != second {
		t.Fatal(inputs, err)
	}
	old := inputs[0]
	if err := st.SetRepairProposal(old, "PRIVATE_LOG", false); err != nil {
		t.Fatal(err)
	}
	raw := reader.call("history", args{"reference": recent.NextBefore}, &recent)
	if !strings.Contains(raw, "Save a note.") || strings.Contains(raw, "PRIVATE_LOG") {
		t.Fatal(raw)
	}
	if err := st.AcceptDecision(old); err == nil {
		t.Fatal("accepted old ID")
	}
}
