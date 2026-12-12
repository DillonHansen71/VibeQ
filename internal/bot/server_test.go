package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func vcs(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@local", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func fixture(t *testing.T) string {
	t.Helper()
	bin, err := filepath.Abs("../testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	repo := t.TempDir()
	vcs(t, repo, "init", "-b", "main")
	vcs(t, repo, "commit", "--allow-empty", "-m", "initial")
	cfg := config.Default()
	cfg.AutoMerge = true
	cfg.RetryLimit = 0
	cfg.Commands.Work = []string{"sh", "-ec", `echo note > notes
echo 'VIBEQ_SUMMARY=Saved a note.'
echo 'VIBEQ_TRY=Open Notes and find the new message.'
echo 'VIBEQ_NOTE=The tablet layout still needs a look.'
echo PRIVATE_WORK_LOG`}
	cfg.Commands.Review = []string{"sh", "-c", "echo PRIVATE_REVIEW_LOG"}
	cfg.Commands.Plan = []string{"sh", "-ec", `
if test "$VIBEQ_PLAN_KIND" = discussion;then
case "$(cat)" in
	*'"message":"yes"'*) echo '{"message":"Great.","agreed":true}' ;;
	*) echo '{"message":"Ready to add notes?","proposal":"Save a note.","action":"approve_plan"}' ;;
esac
else echo 'Save the note and read it again.';fi`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", "echo HIDDEN_CHECK; test -s notes"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	return repo
}

type testAgent struct {
	t      *testing.T
	s      *Server
	client *mcp.ClientSession
	chat   string
}

func connect(t *testing.T, o Options) testAgent {
	t.Helper()
	s, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a, b := mcp.NewInMemoryTransports()
	ss, err := s.MCP.Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	return agentAt(t, s, b)
}
func agentAt(t *testing.T, s *Server, tr mcp.Transport) testAgent {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return testAgent{t: t, s: s, client: cs}
}
func (a testAgent) toolNames() []string {
	a.t.Helper()
	list, err := a.client.ListTools(a.t.Context(), nil)
	if err != nil {
		a.t.Fatal(err)
	}
	var out []string
	for _, tool := range list.Tools {
		out = append(out, tool.Name)
	}
	slices.Sort(out)
	return out
}

type args = map[string]any

func (a testAgent) do(ctx context.Context, name string, in args) (*mcp.CallToolResult, error) {
	p := &mcp.CallToolParams{Name: "vibeq_" + name, Arguments: in}
	if a.chat != "" {
		p.Meta = mcp.Meta{"gen_ai.conversation.id": a.chat, "gen_ai.tool.call.id": "call-123"}
	}
	return a.client.CallTool(ctx, p)
}
func (a testAgent) call(name string, in args, out any) string {
	a.t.Helper()
	r, err := a.do(a.t.Context(), name, in)
	if err != nil {
		a.t.Fatal(name, err)
	}
	if r.IsError {
		a.t.Fatalf("%s: %s", name, r.Content[0].(*mcp.TextContent).Text)
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		a.t.Fatal(err)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			a.t.Fatalf("%s %v: %s", name, err, b)
		}
	}
	for _, bad := range []string{"PRIVATE_", "HIDDEN_CHECK", a.s.opts.Repo, "config_snapshot", "commands.work"} {
		if strings.Contains(string(b), bad) {
			a.t.Fatalf("private data in %s: %s", name, b)
		}
	}
	return string(b)
}
func (a testAgent) reject(name string, in args) {
	a.t.Helper()
	r, err := a.do(a.t.Context(), name, in)
	if err == nil && !r.IsError {
		a.t.Fatalf("unexpectedly accepted %s: %+v", name, r)
	}
}
func (a testAgent) send(id, desc string) string {
	a.t.Helper()
	var r receipt
	a.call("submit", args{"request_id": id, "description": desc}, &r)
	if r.Task == "" {
		a.t.Fatalf("no id: %+v", r)
	}
	return r.Task
}
func (a testAgent) get(id string) taskResult {
	a.t.Helper()
	var r taskResult
	a.call("task", args{"task_id": id}, &r)
	return r
}
func (a testAgent) run() {
	a.t.Helper()
	if err := engine.RunOnce(a.t.Context(), a.s.opts.Repo); err != nil {
		a.t.Fatal(err)
	}
}

func TestScopedBotSubmitAndReplay(t *testing.T) {
	repo := fixture(t)
	o := Options{Repo: repo, Name: "Grok Bot", Mode: config.Vibing, PerChat: true, Allow: []string{"submit", "reply"}}
	a := connect(t, o)
	want := []string{"vibeq_events", "vibeq_list", "vibeq_project", "vibeq_propose_fix", "vibeq_reply", "vibeq_start", "vibeq_start_batch", "vibeq_submit", "vibeq_submit_batch", "vibeq_task"}
	if got := a.toolNames(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	a.reject("list", args{})
	a.chat = "short"
	a.reject("project", args{})
	a.chat = strings.Repeat("a", 64)
	a.call("project", args{}, nil)
	a.reject("submit", args{"request_id": "a", "description": "save", "command": "echo MALICIOUS"})
	a.reject("submit", args{"request_id": "a", "description": "save", "branch": "other"})
	a.reject("submit", args{"request_id": "a", "description": "save", "delivery": "github"})
	a.reject("submit", args{"request_id": "a", "description": "save", "check": "true"})
	first := a.send("1", "Save a note")
	if again := a.send("1", "Save a note"); again != first {
		t.Fatal(first, again)
	}
	a.reject("submit", args{"request_id": "1", "description": "another"})
	other := a
	other.chat = strings.Repeat("b", 64)
	other.reject("task", args{"task_id": first})
	other.reject("events", args{"task_id": first})
	other.reject("submit", args{"request_id": "1", "description": "wait", "after": []string{first}})
	second := other.send("1", "Save a note")
	if first == second {
		t.Fatal("merged separate conversations")
	}
	plain, err := engine.SubmitRequest(repo, engine.Request{Requester: "Grok Bot", Prompt: "LOCAL OWNER DETAILS", Mode: config.Vibing, Backlog: true})
	if err != nil {
		t.Fatal(err)
	}
	a.reject("task", args{"task_id": plain})
	a.reject("start", args{"task_id": plain})
	a.reject("events", args{"task_id": plain})
	var page listResult
	a.call("list", args{}, &page)
	if len(page.Tasks) != 1 || page.Tasks[0].ID != first {
		t.Fatal(page)
	}
	a.run()
	task := a.get(first)
	if len(task.Decisions) != 1 || task.Decisions[0].Kind != "merge" || len(task.Decisions[0].Tools) != 0 || task.Request.Status != "merge_pending" ||
		len(task.Guidance) != 1 || task.Guidance[0].Try != "Open Notes and find the new message." || task.Guidance[0].Note != "The tablet layout still needs a look." || task.CheckNote != "" || len(task.Outcome) != 1 || task.Outcome[0] != "Saved a note." || len(task.Files) != 0 || len(task.Checks) != 2 {
		t.Fatalf("bad summary: %+v", task)
	}
	if task.Checks[1].Kind != "project" || task.Checks[1].Name != "Proposed change · project check" {
		t.Fatal(task.Checks)
	}
	d := task.Decisions[0]
	a.reject("merge", args{"task_id": first, "decision_id": d.ID, "revision": d.Revision})
	a.reject("reply", args{"task_id": first, "decision_id": d.ID, "message": "merge it"})
	var events store.EventPage
	a.call("events", args{"limit": 2}, &events)
	if len(events.Events) != 2 || !events.HasMore || events.Cursor == 0 {
		t.Fatal(events)
	}
	cursor := events.Cursor
	a.call("events", args{"after": cursor}, &events)
	if len(events.Events) == 0 {
		t.Fatal("no later events")
	}
	for _, e := range events.Events {
		if e.Task != first || e.Sequence <= cursor {
			t.Fatal(e)
		}
	}
	unscoped := connect(t, Options{Repo: repo, Name: "Grok Bot", Branch: "main"})
	unscoped.reject("task", args{"task_id": first})
	unscoped.reject("submit", args{"request_id": "3", "description": "save"})
	o.Allow = nil
	ro := connect(t, o)
	ro.chat = a.chat
	if got := ro.get(first); got.Request.ID != first {
		t.Fatal(got)
	}
	ro.reject("submit", args{"request_id": "2", "description": "save again"})
}

func TestReplyIsNeverApprovalAndMergeNeedsExactVersion(t *testing.T) {
	repo := fixture(t)
	o := Options{Repo: repo, Name: "Grok Bot", Allow: []string{"submit", "reply"}}
	a := connect(t, o)
	id := a.send("one", "Save a note")
	a.run()
	get := func(a testAgent) decision {
		t.Helper()
		v := a.get(id)
		if len(v.Decisions) != 1 {
			t.Fatalf("wanted one decision %+v", v)
		}
		return v.Decisions[0]
	}
	plan := get(a)
	if plan.Action != "approve_plan" || !slices.Equal(plan.Tools, []string{"vibeq_reply"}) {
		t.Fatal(plan)
	}
	in := args{"task_id": id, "decision_id": plan.ID, "message": "yes"}
	a.call("reply", in, nil)
	a.reject("reply", in)
	a.run()
	again := get(a)
	if again.ID == plan.ID || again.Proposal != plan.Proposal || !strings.Contains(again.Message, "separate approval") {
		t.Fatal(again)
	}
	o.Allow = []string{"approve"}
	planner := connect(t, o)
	planner.reject("approve", args{"task_id": id, "decision_id": plan.ID})
	planner.call("approve", args{"task_id": id, "decision_id": again.ID}, nil)
	a.run()
	merge := get(planner)
	if merge.Kind != "merge" || merge.Revision == "" || len(merge.Tools) != 0 {
		t.Fatal(merge)
	}
	planner.reject("approve", args{"task_id": id, "decision_id": merge.ID})
	o.Allow = []string{"merge", "diff"}
	approver := connect(t, o)
	approval := args{"task_id": id, "decision_id": merge.ID, "revision": merge.Revision}
	approver.reject("merge", args{"task_id": id, "decision_id": merge.ID, "revision": strings.Repeat("0", 40)})
	var patch patchResult
	approver.call("changes", approval, &patch)
	if !strings.Contains(patch.Patch, "+note") || patch.Revision != merge.Revision {
		t.Fatal(patch)
	}
	approver.call("merge", approval, nil)
	approver.reject("merge", approval)
	a.run()
	got := a.get(id)
	if got.Request.Status != "complete" || got.Landing != vcs(t, repo, "rev-parse", "main") {
		t.Fatal(got)
	}
	var page store.EventPage
	a.call("events", args{"task_id": id}, &page)
	var approvals []string
	for _, e := range page.Events {
		if e.Kind == "approval" {
			approvals = append(approvals, fmt.Sprintf("%s %s", e.Step, e.Source))
		}
	}
	if !slices.Equal(approvals, []string{"approve_plan Bot · Grok Bot", "merge Bot · Grok Bot"}) {
		t.Fatal(approvals)
	}
}

func TestSimultaneousRetriesCreateOneCard(t *testing.T) {
	a := connect(t, Options{Repo: fixture(t), Name: "Grok Bot", Allow: []string{"submit"}})
	const count = 8
	type response struct {
		id  string
		err error
	}
	responses := make(chan response, count)
	for range count {
		go func() {
			result, err := a.do(t.Context(), "submit", args{"request_id": "same", "description": "Save notes", "save_for_later": true})
			if err != nil {
				responses <- response{err: err}
				return
			}
			if result.IsError {
				responses <- response{err: fmt.Errorf("submit: %v", result.Content[0])}
				return
			}
			var receipt receipt
			raw, err := json.Marshal(result.StructuredContent)
			if err == nil {
				err = json.Unmarshal(raw, &receipt)
			}
			responses <- response{id: receipt.Task, err: err}
		}()
	}
	var original string
	for range count {
		r := <-responses
		if r.err != nil || r.id == "" || original != "" && original != r.id {
			t.Errorf("retry: %+v, first %s", r, original)
		}
		original = r.id
	}
	var page listResult
	a.call("list", args{}, &page)
	if len(page.Tasks) != 1 || page.Tasks[0].ID != original || page.Tasks[0].Status != "backlog" {
		t.Fatal(page)
	}
}

func TestRelatedRequestsRespectChatScope(t *testing.T) {
	repo := fixture(t)
	a := connect(t, Options{Repo: repo, Name: "Grok Bot", Allow: []string{"submit"}, PerChat: true})
	a.chat = strings.Repeat("a", 64)
	original := a.send("first", "Twice per week")
	b := a
	b.chat = strings.Repeat("b", 64)
	next := args{"request_id": "next", "description": "Also add help", "follow_up_to": original, "save_for_later": true}
	b.reject("submit", next)
	var saved receipt
	a.call("submit", next, &saved)
	if saved.Task == "" || len(a.get(saved.Task).Related) != 1 || !a.get(saved.Task).Related[0].Original {
		t.Fatal(saved)
	}
	outside, err := engine.SubmitRequest(repo, engine.Request{Prompt: "PRIVATE_OWNER title", Mode: config.Vibing, Backlog: true, FollowUp: original})
	if err != nil {
		t.Fatal(err)
	}
	card := a.get(original)
	if len(card.Related) != 1 || card.Related[0].ID != saved.Task {
		t.Fatal(card.Related)
	}
	raw := a.call("events", args{}, nil)
	if strings.Contains(raw, outside) || !strings.Contains(raw, saved.Task) {
		t.Fatal(raw)
	}
	a.reject("task", args{"task_id": outside})
}
