package bot

import (
	"fmt"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

func TestMyBatchCountsAcrossPagesWithDifferentOwners(t *testing.T) {
	repo := fixture(t)
	a := connect(t, Options{Repo: repo, Name: "Bot", Mode: config.Vibing, PerChat: true, Allow: []string{"submit"}})
	a.chat = strings.Repeat("a", 64)
	other := a
	other.chat = strings.Repeat("b", 64)
	private := other.send("secret", "PRIVATE_UNRELATED")
	var cards []args
	for i := 1; i <= 30; i++ {
		cards = append(cards, args{"description": fmt.Sprintf("Update receipt %d", i)})
	}
	var b batchResult
	a.call("submit_batch", args{"request_id": "group", "requests": cards, "save_for_later": true}, &b)
	all := args{"batch_id": b.Batch, "limit": 10}
	other.reject("list", all)
	a.reject("list", args{"batch_id": "unknown"})
	a.reject("list", args{"before": private})
	a.reject("list", args{"view": "no-such-view"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st := a.s.st
	must(st.SetStatus(b.Tasks[3], "cancelled"))
	must(st.SetStatus(b.Tasks[4], "complete"))
	must(st.SetStatus(b.Tasks[5], "paused"))
	must(st.SetStatus(b.Tasks[6], "published"))
	p, err := st.GetParent(b.Tasks[7])
	must(err)
	must(st.SetPrerequisites(p, []string{private}))
	must(st.SetStatus(p.ID, "queued"))
	newer := a.send("newer", "Separate task")
	a.reject("list", args{"batch_id": b.Batch, "before": newer})
	var first listResult
	a.call("list", all, &first)
	if len(first.Tasks) != 10 || first.Tasks[0].Position != 30 || first.Tasks[0].BatchID != b.Batch || first.NextBefore != b.Tasks[20] ||
		first.Counts.Total != 30 || first.Counts.Saved != 25 || first.Counts.Done != 2 || first.Counts.Open != 27 || first.Counts.Cancelled != 1 || first.Counts.Paused != 1 {
		t.Fatalf("%+v", first)
	}
	all["before"] = first.NextBefore
	var second listResult
	a.call("list", all, &second)
	if second.NextBefore != b.Tasks[10] || second.Tasks[0].ID != b.Tasks[19] || second.Counts != first.Counts {
		t.Fatal(second)
	}
	all["before"] = second.NextBefore
	var third listResult
	out := a.call("list", all, &third)
	if len(third.Tasks) != 10 || third.NextBefore != "" || !strings.Contains(out, "another project request") || strings.Contains(out, private) {
		t.Fatal(out)
	}
	for view, n := range map[string]int{"needs_input": 0, "done": 2, "paused": 1, "cancelled": 1} {
		var page listResult
		a.call("list", args{"view": view, "batch_id": b.Batch}, &page)
		if page.Counts != first.Counts || len(page.Tasks) != n {
			t.Fatal(view, page)
		}
	}
	var unfiltered listResult
	a.call("list", args{"view": "saved", "limit": 25}, &unfiltered)
	if unfiltered.Counts.Total != 31 || len(unfiltered.Tasks) != 25 || unfiltered.NextBefore != "" {
		t.Fatal(unfiltered)
	}
}

func TestBotCountsCardsAndDecisionsSeparately(t *testing.T) {
	repo := fixture(t)
	a := connect(t, Options{Repo: repo, Name: "Bot", Mode: config.Vibing, Allow: []string{"submit"}})
	id := a.send("key", "Submit this work")
	a.run()
	var page listResult
	a.call("list", args{"view": "needs_input"}, &page)
	if len(page.Tasks) != 1 || !page.Tasks[0].NeedsInput || page.Tasks[0].Decisions != 1 || page.Tasks[0].ID != id ||
		page.Counts != (store.RequestCounts{Total: 1, Open: 1, NeedsInput: 1, Decisions: 1}) {
		t.Fatal(page)
	}
	for _, key := range []string{"preview", "settings"} {
		if err := a.s.st.InsertSubtask(store.Subtask{ParentID: id, Key: key, Deliverable: key, Status: "merge_pending", Required: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.call("list", args{"view": "needs_input"}, &page)
	if len(page.Tasks) != 1 || page.Tasks[0].Decisions != 2 || page.Counts.NeedsInput != 1 || page.Counts.Decisions != 2 || len(a.get(id).Decisions) != 2 {
		t.Fatal(page)
	}
}
