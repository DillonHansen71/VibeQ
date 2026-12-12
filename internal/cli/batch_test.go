package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func TestPreviewAndStartOrderedBatch(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = true
	cfg.Commands.Plan = []string{"echo", "Save and show the choice."}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_TASK_PROMPT" in
  "Save weekly email") echo weekly > schedule;;
  "Show weekly email") grep -q weekly schedule;echo weekly > display;;
  *) exit 4;;
 esac`}
	cfg.Commands.Review = []string{"test", "-f", "schedule"}
	cfg.Commands.Acceptance = []string{"grep", "-q", "weekly", "schedule"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	reject := func(args ...string) {
		t.Helper()
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal(args)
		}
	}
	opts := []string{"batch", "--ordered", "--branch", "main", "--backlog", "--json", "--mode", "vibing", "--from", "Planner", "--request-id", "weekly"}
	cards := []string{"Save weekly email", "Show weekly email"}
	var preview engine.BatchPreview
	temp := append(slices.Clone(opts), "--preview")
	if err := json.Unmarshal([]byte(cmd(append(temp, cards...)...)), &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Backlog || len(preview.Items) != 2 || !slices.Equal(preview.Items[1].After, []int{1}) || !slices.Equal(preview.Items[0].Overlap, []int{2}) || len(snap(t, repo).Tasks) != 0 || !strings.Contains(preview.Merge, "Approve each") {
		t.Fatal(preview)
	}
	var result store.BatchReceipt
	args := append(slices.Clone(opts), cards...)
	raw := cmd(args...)
	if err := json.Unmarshal([]byte(raw), &result); err != nil || len(result.Tasks) != 2 || result.ID == "" {
		t.Fatal(raw, err)
	}
	if cmd(args...) != raw {
		t.Fatal("changed receipt")
	}
	reject(append(slices.Clone(opts), "Save weekly email")...)
	reject("submit", "--from", "Planner", "--request-id", "weekly", "Save weekly email")
	reject("start-batch", "unknown")
	if got := cmd("history", result.ID); !strings.Contains(got, result.Tasks[0]) || !strings.Contains(got, result.Tasks[1]) {
		t.Fatal(got)
	}
	if got := cmd("show", result.Tasks[1]); !strings.Contains(got, "Batch "+result.ID+" · 2 of 2") || !strings.Contains(got, "After "+result.Tasks[0]) {
		t.Fatal(got)
	}
	cmd("start", result.Tasks[0])
	cmd("worker", "--once")
	if got := cmd("start-batch", result.ID); !strings.Contains(got, "Started 1") {
		t.Fatal(got)
	}
	if got := cmd("start-batch", result.ID); !strings.Contains(got, "Started 0") {
		t.Fatal(got)
	}
	cmd("worker", "--once")
	s := snap(t, repo)
	if len(s.Tasks) != 2 || len(s.Inbox()) != 1 || s.Inbox()[0].ParentID != result.Tasks[0] || taskNamed(t, s, "Show weekly").Status != "queued" {
		t.Fatal(s.Inbox(), s.Tasks)
	}
	cmd("accept", s.Inbox()[0].ID)
	cmd("worker", "--once")
	next := snap(t, repo)
	if len(next.Inbox()) != 1 || next.Inbox()[0].ParentID != result.Tasks[1] || taskNamed(t, next, "Show weekly").BaseCommit != git(t, repo, "rev-parse", "main") {
		t.Fatal(next.Inbox(), next.Tasks)
	}
	cmd("accept", next.Inbox()[0].ID)
	cmd("worker", "--once")
	if git(t, repo, "show", "main:display") != "weekly" || cmd(args...) != raw || len(snap(t, repo).Tasks) != 2 {
		t.Fatal("ordered batch failed")
	}
}

func TestBatchRollbackAndSettingsChange(t *testing.T) {
	repo := initRepo(t)
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	b := engine.Batch{Common: engine.Request{Branch: "main", Requester: "Owner", RequestID: "message-31", Backlog: true},
		Items: []engine.BatchItem{{Description: "Save a list"}, {Description: "Read it", After: []int{1}}, {Description: "Empty list", Assignee: "not-configured"}}}
	if _, err := engine.SubmitBatch(repo, b, ""); err == nil || len(snap(t, repo).Tasks) > 0 {
		t.Fatal(err)
	}
	b.Items[2].Assignee = "default"
	b.Common.After = []string{"missing"}
	if _, err := engine.SubmitBatch(repo, b, ""); err == nil || len(snap(t, repo).Tasks) > 0 {
		t.Fatal(err)
	}
	b.Common.After = nil
	preview, err := engine.PreviewBatch(repo, b)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Commands.Work = []string{"echo", "New settings"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SubmitBatch(repo, b, preview.Fingerprint); err == nil || len(snap(t, repo).Tasks) != 0 {
		t.Fatal("accepted old settings", err)
	}
	preview, err = engine.PreviewBatch(repo, b)
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.SubmitBatch(repo, b, preview.Fingerprint)
	if err != nil || len(result.Tasks) != 3 {
		t.Fatal(result, err)
	}
	again, err := engine.PreviewBatch(repo, b)
	if err != nil || again.Items[0].Existing != result.Tasks[0] {
		t.Fatal(again, err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".vibeq", "config.json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if saved, err := engine.SubmitBatch(repo, b, preview.Fingerprint); err != nil || saved.ID != result.ID || !slices.Equal(result.Tasks, saved.Tasks) {
		t.Fatal(saved, err)
	}
}

func TestConcurrentBatchRetriesShareOneReceipt(t *testing.T) {
	repo := initRepo(t)
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	b := engine.Batch{Common: engine.Request{Branch: "main", Requester: "Test", RequestID: "unique"}, Ordered: true}
	for n := range 10 {
		b.Items = append(b.Items, engine.BatchItem{Description: fmt.Sprintf("Review item %d", n)})
	}
	type attempt struct {
		out store.BatchReceipt
		err error
	}
	ch := make(chan attempt, 8)
	for range cap(ch) {
		go func() { out, err := engine.SubmitBatch(repo, b, ""); ch <- attempt{out, err} }()
	}
	var batch store.BatchReceipt
	attempts := make([]attempt, cap(ch))
	for i := range attempts {
		attempts[i] = <-ch
	}
	for i, a := range attempts {
		if a.err != nil || len(a.out.Tasks) != 10 {
			t.Fatalf("submission %d returned %v: %v", i, a.out, a.err)
		}
		if i == 0 {
			batch = a.out
		}
		if batch.ID != a.out.ID || !slices.Equal(batch.Tasks, a.out.Tasks) {
			t.Fatal(batch, a)
		}
	}
	if len(snap(t, repo).Tasks) != 10 {
		t.Fatal("duplicated tasks")
	}
}

func TestBatchStdinPreservesListAndNeverRunsCommands(t *testing.T) {
	repo := initRepo(t)
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	t.Cleanup(func() { os.Stdin = original })
	file, err := os.CreateTemp(t.TempDir(), "requests")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err = file.WriteString("1. Add pickup times\r\n   in the schedule\r\n2. /quit\r\n3. /quit\r\n"); err != nil {
		t.Fatal(err)
	}
	os.Stdin = file
	run := func(args ...string) string {
		t.Helper()
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		return commandOutput(t, repo, append([]string{"batch", "--stdin", "--json", "--backlog"}, args...)...)
	}
	var preview engine.BatchPreview
	if err := json.Unmarshal([]byte(run("--preview")), &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 3 || preview.Items[0].Description != "Add pickup times\nin the schedule" || preview.Items[1].Description != "/quit" || preview.Items[2].Duplicate != 2 || len(snap(t, repo).Tasks) > 0 {
		t.Fatal(preview)
	}
	var receipt store.BatchReceipt
	if err := json.Unmarshal([]byte(run()), &receipt); err != nil {
		t.Fatal(err)
	}
	if len(receipt.Tasks) != 3 || len(snap(t, repo).Tasks) != 3 {
		t.Fatal(receipt)
	}
	if cli.Run([]string{"--repo", repo, "batch", "--stdin", "Also arguments"}) == 0 {
		t.Fatal("two inputs accepted")
	}
}

func TestBatchesMatchScopedDecisionsAndQueue(t *testing.T) {
	repo := initRepo(t)
	cmd := func(args ...string) string { t.Helper(); return commandOutput(t, repo, args...) }
	if out := cmd("batches", "--json"); out != "[]" {
		t.Fatal(out)
	}
	if err := config.Save(repo, config.Default()); err != nil {
		t.Fatal(err)
	}
	makeGroup := func(name string, descriptions ...string) store.BatchReceipt {
		t.Helper()
		var result store.BatchReceipt
		out := cmd(append([]string{"batch", "--json", "--backlog", "--from", name}, descriptions...)...)
		if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Tasks) != len(descriptions) {
			t.Fatal(out, err)
		}
		return result
	}
	alpha := makeGroup("Human", "Fix the typo")
	beta := makeGroup("Bot", "Add daily schedule", "Try weekly schedule", "Edit guide")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(repo)
	must(err)
	defer st.Close()
	must(st.SetStatus(alpha.Tasks[0], "merge_pending"))
	must(st.SetStatus(beta.Tasks[0], "running"))
	must(st.SetStatus(beta.Tasks[2], "cancelled"))
	for _, key := range []string{"page", "settings"} {
		must(st.InsertSubtask(store.Subtask{ParentID: beta.Tasks[0], Key: key, Deliverable: key, Status: "merge_pending", Required: true}))
	}
	type detail struct {
		ID        string              `json:"batch_id"`
		Requester string              `json:"requester"`
		Counts    store.RequestCounts `json:"counts"`
		Cards     []struct {
			ID        string `json:"task_id"`
			Decisions int    `json:"decision_count"`
		} `json:"cards"`
	}
	var list []detail
	must(json.Unmarshal([]byte(cmd("batches", "--json")), &list))
	if len(list) != 2 || list[0].ID != beta.ID || list[1].ID != alpha.ID || list[0].Cards != nil || list[0].Requester != "Bot" {
		t.Fatal(list)
	}
	var group detail
	out := cmd("batches", "--json", beta.ID)
	must(json.Unmarshal([]byte(out), &group))
	want := store.RequestCounts{Total: 3, Open: 2, Cancelled: 1, Saved: 1, NeedsInput: 1, Decisions: 2}
	if group.Counts != want || list[0].Counts != want || len(group.Cards) != 3 || group.Cards[0].Decisions != 2 || strings.Contains(out, alpha.Tasks[0]) {
		t.Fatal(out)
	}
	for i, c := range group.Cards {
		if c.ID != beta.Tasks[i] {
			t.Fatal(group)
		}
	}
	for _, c := range []string{"inbox", "queue"} {
		raw := cmd(c, "--batch", beta.ID, "--json")
		var items []struct {
			Parent string `json:"parent_id"`
		}
		must(json.Unmarshal([]byte(raw), &items))
		if len(items) != 2 || items[0].Parent != beta.Tasks[0] || items[1].Parent != beta.Tasks[0] || strings.Contains(raw, alpha.Tasks[0]) {
			t.Fatal(c, raw)
		}
	}
	view := cmd("batches", beta.ID)
	if !strings.Contains(view, "2 decisions") || !strings.Contains(view, "vibeq inbox --batch "+beta.ID) || strings.Contains(view, alpha.ID) {
		t.Fatal(view)
	}
	for _, args := range [][]string{{"batches", "unknown"}, {"queue", "--batch", "unknown"}, {"inbox", "--batch", ""}, {"batches", "--json", ""}} {
		if cli.Run(append([]string{"--repo", repo}, args...)) == 0 {
			t.Fatal(args)
		}
	}
}
