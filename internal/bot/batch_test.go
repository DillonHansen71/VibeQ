package bot

import (
	"slices"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func TestBotBatchScopedPreviewAndStart(t *testing.T) {
	repo := fixture(t)
	o := Options{Repo: repo, Name: "Grok Bot", Mode: config.Vibing, PerChat: true, Allow: []string{"submit"}}
	a := connect(t, o)
	a.chat = strings.Repeat("a", 64)
	other := a
	other.chat = strings.Repeat("b", 64)
	hidden := other.send("one", "Save note")
	cards := []args{{"description": "Save note"}, {"description": "Design the sidebar", "after_cards": []int{1}, "success": "The note is visible on a phone."}}
	input := args{"request_id": "A", "requests": cards, "preview_only": true, "save_for_later": true}
	var preview batchResult
	raw := a.call("submit_batch", input, &preview)
	if preview.Preview == nil || len(preview.Preview.Items) != 2 || strings.Contains(raw, hidden) || preview.Preview.Items[0].Existing != "" || strings.Contains(raw, "PRIVATE_") {
		t.Fatal(raw)
	}
	var list listResult
	a.call("list", args{}, &list)
	if len(list.Tasks) != 0 {
		t.Fatal("preview changed queue", list)
	}
	a.reject("submit_batch", args{"request_id": "one", "requests": cards, "after": []string{hidden}})
	a.reject("submit_batch", args{"request_id": "one", "requests": []args{{"description": "Hi", "check": "BAD"}}})
	a.reject("submit_batch", args{"request_id": "one", "requests": []args{{"description": "Hi", "branch": "other"}}})
	a.reject("submit_batch", args{"request_id": "one", "requests": []args{{"description": "Hi", "after_cards": []int{1}}}})
	input["preview_only"] = false
	var first, again batchResult
	a.call("submit_batch", input, &first)
	a.call("submit_batch", input, &again)
	if first.Batch == "" || first.Batch != again.Batch || len(first.Tasks) != 2 || !slices.Equal(first.Tasks, again.Tasks) {
		t.Fatal(first, again)
	}
	a.reject("submit_batch", args{"request_id": "A", "requests": cards})
	a.reject("submit", args{"request_id": "A", "description": "Another"})
	second := a.get(first.Tasks[1])
	if second.Batch == nil || second.Batch.ID != first.Batch || second.Batch.Position != 2 || len(second.After) != 1 || second.After[0].ID != first.Tasks[0] || second.Request.Status != "backlog" {
		t.Fatal(second)
	}
	other.reject("start_batch", args{"batch_id": first.Batch})
	other.reject("task", args{"task_id": first.Tasks[0]})
	if _, err := engine.SubmitRequest(repo, engine.Request{Branch: "main", Mode: config.Vibes, Requester: "Grok Bot", Prompt: "Visible only locally", Backlog: true}); err != nil {
		t.Fatal(err)
	}
	var see batchResult
	a.call("submit_batch", args{"request_id": "peek", "requests": []args{{"description": "Save note"}, {"description": "Visible only locally"}}, "preview_only": true}, &see)
	if see.Preview == nil || see.Preview.Items[0].Existing != first.Tasks[0] || see.Preview.Items[1].Existing != "" {
		t.Fatal(see)
	}
	a.call("start_batch", args{"batch_id": first.Batch}, nil)
	a.call("start_batch", args{"batch_id": first.Batch}, nil)
	if a.get(first.Tasks[1]).Request.Status != "queued" {
		t.Fatal("remained saved")
	}
	snap, err := a.s.st.TaskSnapshot(first.Tasks[1])
	if err != nil || !strings.Contains(snap.Tasks[0].Prompt, "The note is visible") {
		t.Fatal(err, snap)
	}
	if cfg, err := config.Parse(snap.Tasks[0].ConfigSnapshot); err != nil || cfg.AutoMerge || cfg.Remote.Push {
		t.Fatal("unsafe settings", err)
	}
	var events store.EventPage
	a.call("events", args{}, &events)
	for _, e := range events.Events {
		if e.Task == hidden {
			t.Fatal(e)
		}
	}
}

func TestPerCardWaitAndSuggestionsCannotCrossBotConversations(t *testing.T) {
	repo := fixture(t)
	a := connect(t, Options{Repo: repo, Name: "Bot", Mode: config.Vibing, PerChat: true, Allow: []string{"submit"}})
	a.chat = strings.Repeat("f", 64)
	b := a
	b.chat = strings.Repeat("c", 64)
	theirs := b.send("prior", "Display weekly receipts")
	mine := a.send("prior", "Save weekly receipts")
	draft := args{"request_id": "demo", "requests": []args{{"description": "Email weekly receipts"}, {"description": "Change colors"}}, "preview_only": true}
	var p batchResult
	a.call("submit_batch", draft, &p)
	if p.Preview == nil || !slices.Equal(p.Preview.Items[0].Similar, []string{mine}) {
		t.Fatalf("%+v", p.Preview)
	}
	for _, preview := range []bool{true, false} {
		a.reject("submit_batch", args{"request_id": "demo", "requests": []args{{"description": "Email weekly receipts", "after_tasks": []string{theirs}}}, "preview_only": preview})
	}
	card := args{"description": "Email weekly receipts", "after_tasks": []string{mine, mine}}
	draft["requests"] = []args{card, {"description": "Change colors"}}
	draft["preview_only"] = false
	var result batchResult
	a.call("submit_batch", draft, &result)
	if len(result.Tasks) != 2 || len(a.get(result.Tasks[0]).After) != 1 || a.get(result.Tasks[0]).After[0].ID != mine || len(a.get(result.Tasks[1]).After) != 0 {
		t.Fatal(result)
	}
	delete(card, "after_tasks")
	a.reject("submit_batch", draft)
}
