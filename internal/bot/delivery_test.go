package bot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
	"vibeq/internal/testutil"
)

func (a testAgent) oneDecision(id string) decision {
	a.t.Helper()
	v := a.get(id)
	if len(v.Decisions) != 1 {
		a.t.Fatalf("wanted one decision %+v", v)
	}
	return v.Decisions[0]
}

func TestBotConflictKeepsApprovalSeparate(t *testing.T) {
	repo := fixture(t)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConflictPolicy = "needs_input"
	cfg.Commands.Rework = []string{"sh", "-ec", `
test "$VIBEQ_CONFLICT_FIX" = 1
grep -q '^<<<<<<<' notes
case "$VIBEQ_PROMPT" in *"Keep the introduction"*) ;; *) exit 1;; esac
printf 'introduction\nnote\n' > notes
echo "VIBEQ_SUMMARY=Kept the introduction and added a note."`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	o := Options{Repo: repo, Name: "Assistant", Mode: config.Vibing, Allow: []string{"submit", "reply", "approve", "merge", "diff"}}
	a := connect(t, o)
	id := a.send("one", "Save a note")
	a.run()
	d := a.oneDecision(id)
	if err := os.WriteFile(filepath.Join(repo, "notes"), []byte("introduction\n"), 0600); err != nil {
		t.Fatal(err)
	}
	vcs(t, repo, "add", "notes")
	vcs(t, repo, "commit", "-m", "concurrent note")
	tip := vcs(t, repo, "rev-parse", "HEAD")
	first := args{"task_id": id, "decision_id": d.ID, "revision": d.Revision}
	a.call("merge", first, nil)
	a.run()
	conflict := a.oneDecision(id)
	if conflict.Kind != "conflict" || !slices.Contains(conflict.Tools, "vibeq_propose_fix") || slices.Contains(conflict.Tools, "vibeq_merge") {
		t.Fatal(conflict)
	}
	a.reject("merge", first)
	fix := args{"task_id": id, "decision_id": conflict.ID, "message": "Keep the introduction first, then add the note."}
	a.call("propose_fix", fix, nil)
	a.reject("propose_fix", fix)
	a.run()
	draft := a.oneDecision(id)
	if draft.Action != "apply_fix" || draft.Revision == "" || draft.Revision == d.Revision || !slices.Contains(draft.Tools, "vibeq_merge") || slices.Contains(draft.Tools, "vibeq_approve") {
		t.Fatal(draft)
	}
	a.reject("approve", args{"task_id": id, "decision_id": draft.ID})
	a.reject("merge", args{"task_id": id, "decision_id": draft.ID, "revision": d.Revision})
	approval := args{"task_id": id, "decision_id": draft.ID, "revision": draft.Revision}
	var patch patchResult
	a.call("changes", approval, &patch)
	if patch.Revision != draft.Revision || !strings.Contains(patch.Patch, "+note") || strings.Contains(patch.Patch, "-introduction") || tip != vcs(t, repo, "rev-parse", "HEAD") {
		t.Fatal(patch)
	}
	vcs(t, repo, "commit", "--allow-empty", "-m", "another update")
	outdated := a.oneDecision(id)
	if outdated.ID != draft.ID || outdated.Action != "propose_fix" || slices.Contains(outdated.Tools, "vibeq_merge") || !strings.Contains(outdated.Message, "project changed") {
		t.Fatal(outdated)
	}
	a.reject("merge", approval)
	a.call("changes", approval, &patch)
	fix["decision_id"] = outdated.ID
	a.call("propose_fix", fix, nil)
	a.run()
	a.reject("merge", approval)
	draft = a.oneDecision(id)
	approval = args{"task_id": id, "decision_id": draft.ID, "revision": draft.Revision}
	a.call("merge", approval, nil)
	a.reject("merge", approval)
	a.run()
	if got := a.get(id); got.Request.Status != "complete" || got.Landing != draft.Revision || vcs(t, repo, "show", "main:notes") != "introduction\nnote" {
		t.Fatal(got)
	}
}

func TestBotOnlyPublishesApprovedReview(t *testing.T) {
	repo := fixture(t)
	remote := testutil.GitHub(t, repo)
	base := vcs(t, repo, "rev-parse", "HEAD")
	o := Options{Repo: repo, Name: "Assistant", Mode: config.Vibing, Delivery: store.DeliverReview, Allow: []string{"submit", "approve", "reply"}}
	a := connect(t, o)
	id := a.send("publish", "Save a note")
	a.run()
	d := a.oneDecision(id)
	if d.Kind != "publish" || d.Revision == "" || len(d.Tools) > 0 {
		t.Fatal(d)
	}
	a.reject("approve", args{"task_id": id, "decision_id": d.ID})
	a.reject("reply", args{"task_id": id, "decision_id": d.ID, "message": "yes"})
	approval := args{"task_id": id, "decision_id": d.ID, "revision": d.Revision}
	a.reject("publish", approval)
	o.Allow = []string{"publish", "diff"}
	publisher := connect(t, o)
	var patch patchResult
	publisher.call("changes", approval, &patch)
	if !strings.Contains(patch.Patch, "+note") || patch.Revision != d.Revision {
		t.Fatal(patch)
	}
	publisher.reject("publish", args{"task_id": id, "decision_id": d.ID, "revision": base})
	if refs := vcs(t, remote, "for-each-ref", "refs/heads/vibeq"); refs != "" {
		t.Fatal("published without separate approval")
	}
	publisher.call("publish", approval, nil)
	publisher.reject("publish", approval)
	a.run()
	var got taskResult
	raw := a.call("task", args{"task_id": id}, &got)
	if got.Request.Status != "published" || len(got.PRs) != 1 || got.PRs[0].URL != "https://github.com/fixture/project/pull/1" || strings.Contains(raw, "Keep the previous default") || len(got.Files) > 0 {
		t.Fatal(raw)
	}
	if vcs(t, remote, "rev-parse", "vibeq/"+id) != d.Revision || vcs(t, remote, "rev-parse", "main") != base {
		t.Fatal("unexpected review branch")
	}
	publisher.reject("merge", approval)
	o.Allow = []string{"merge"}
	if s, err := Open(o); err == nil {
		s.Close()
		t.Fatal("host merge allowed")
	}
	vcs(t, repo, "remote", "set-url", "origin", "https://github.com/other/place.git")
	a.reject("submit", args{"request_id": "2", "description": "another"})
	_, err := engine.SubmitRequest(repo, engine.Request{Requester: "Assistant", RequestID: "new", BotScope: strings.Repeat("a", 64), BotProject: "fixture/project", Branch: "main", Mode: config.Vibing, Prompt: "another", Delivery: store.DeliverReview})
	if err == nil || !strings.Contains(err.Error(), "project changed") {
		t.Fatal(err)
	}
}
