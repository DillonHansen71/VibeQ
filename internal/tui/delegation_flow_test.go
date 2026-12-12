package tui_test

import (
	"encoding/json"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"vibeq/internal/bot"
	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

// Open a fresh client and server on every call. Nothing in this test can
// depend on a bot session or TUI instance remembering a previous decision.
func reconnectAndCall(t *testing.T, repo, tool string, in, out any) string {
	t.Helper()
	server, err := bot.Open(bot.Options{Repo: repo, Name: "Grok Bot", Branch: "main", PerChat: true, Mode: config.Vibing, Allow: []string{"submit", "reply", "history", "diff"}})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	a, b := mcp.NewInMemoryTransports()
	s, err := server.MCP.Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "reconnecting client", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	params := &mcp.CallToolParams{Name: "vibeq_" + tool, Arguments: in}
	params.Meta = mcp.Meta{"gen_ai.conversation.id": strings.Repeat("b", 64)}
	result, err := session.CallTool(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("%s: %s", tool, result.Content[0].(*mcp.TextContent).Text)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if out != nil {
		if err = json.Unmarshal(data, out); err != nil {
			t.Fatal(err, string(data))
		}
	}
	if strings.Contains(string(data), "PRIVATE_LOG") || strings.Contains(string(data), repo) {
		t.Fatal("leaked private output", string(data))
	}
	return string(data)
}

func TestPersonAndReturningBotShareAConflictDecision(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.ConflictPolicy = "propose"
	cfg.Commands.Plan = []string{"echo", "Add the requested option"}
	cfg.Commands.Work = []string{"sh", "-ec", `
echo 'PRIVATE_LOG'
case "$VIBEQ_TASK_PROMPT" in
  "Offer weekly") echo weekly > README.md ;;
  "Offer daily") echo daily > README.md ;;
  "Update the guide") echo guide > guide.md ;;
  *) exit 1 ;;
esac
echo "VIBEQ_SUMMARY=$VIBEQ_TASK_PROMPT"
`}
	cfg.Commands.Review = []string{"sh", "-ec", "test -n \"$VIBEQ_COMMIT\""}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `
case "$VIBEQ_PROMPT" in
  *"Offer weekly"*) grep -q weekly README.md ;;
  *"Offer daily"*) grep -q daily README.md ;;
  *"Update the guide"*) grep -q guide guide.md ;;
  *) exit 2 ;;
esac`}
	cfg.Commands.Rework = []string{"sh", "-ec", `
test "$VIBEQ_CONFLICT_FIX" = 1
grep -q '^<<<<<<<' README.md
echo 'weekly, daily' > README.md
echo 'VIBEQ_SUMMARY=Kept weekly and added daily.'
echo 'VIBEQ_TRY=Choose each schedule.'
`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Offer weekly")
	human := state(t, repo).Tasks[0].ID
	type args = map[string]any
	input := args{"request_id": "stable", "requests": []args{{"description": "Offer daily"}, {"description": "Update the guide"}}}
	var first, again store.BatchReceipt
	reconnectAndCall(t, repo, "submit_batch", input, &first)
	reconnectAndCall(t, repo, "submit_batch", input, &again)
	if len(first.Tasks) != 2 || first.ID != again.ID || len(state(t, repo).Tasks) != 3 {
		t.Fatal(first, again)
	}
	daily, guide := first.Tasks[0], first.Tasks[1]
	work(t, repo)
	inspect := func(done, decisions int) {
		t.Helper()
		var page struct {
			Counts store.RequestCounts `json:"counts"`
			Tasks  []map[string]any    `json:"tasks"`
		}
		text := reconnectAndCall(t, repo, "list", args{"batch_id": first.ID, "view": "needs_input"}, &page)
		if page.Counts.Total != 2 || page.Counts.Done != done || page.Counts.Decisions != decisions || len(page.Tasks) != decisions || strings.Contains(text, human) || strings.Contains(text, "Offer weekly") {
			t.Fatal(text)
		}
	}
	inspect(0, 2)
	m = tui.New(repo)
	submit(&m, "/batches")
	shows(t, &m, "From Grok Bot", "2 decisions")
	press(&m, tea.KeyEnter)
	shows(t, &m, "From Grok Bot", "Offer daily", "Update the guide")
	press(&m, tea.KeyEsc)
	typeText(&m, "i")
	shows(t, &m, "Needs me · 1 of 2", "Batch "+first.ID, "Offer daily", "Update the guide", "From Grok Bot")
	if strings.Contains(m.View(), "Offer weekly") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyTab)
	shows(t, &m, "Merge queue · 1 of 2", "Batch "+first.ID, "From Grok Bot")
	if strings.Contains(m.View(), "Offer weekly") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	submit(&m, "/inbox")
	shows(t, &m, "of 3", "Offer weekly")
	var events store.EventPage
	reconnectAndCall(t, repo, "events", args{"limit": 100}, &events)
	if len(events.Events) == 0 {
		t.Fatal("no initial activity")
	}
	open := func(id string) {
		t.Helper()
		m = tui.New(repo)
		submit(&m, "/inbox")
		press(&m, tea.KeyHome)
		for _, d := range state(t, repo).Inbox() {
			if d.ParentID == id {
				press(&m, tea.KeyEnter)
				shows(t, &m, d.Title)
				return
			}
			press(&m, tea.KeyDown)
		}
		t.Fatalf("missing decision for %s\n%s", id, m.View())
	}
	approve := func(id string) {
		t.Helper()
		open(id)
		typeText(&m, "v")
		shows(t, &m, "Quick review")
		press(&m, tea.KeyEsc)
		typeText(&m, "m")
		work(t, repo)
	}
	approve(human)
	approve(daily)
	inspect(0, 2)
	check := args{"task_id": daily}
	result := reconnectAndCall(t, repo, "task", check, nil)
	if !strings.Contains(result, "apply_fix") || strings.Contains(result, "vibeq_merge") {
		t.Fatal(result)
	}
	approve(guide)
	if git(t, repo, "show", "main:guide.md") != "guide" || git(t, repo, "show", "main:README.md") != "weekly" {
		t.Fatal("independent work waited or resolution landed early")
	}
	inspect(1, 1)
	result = reconnectAndCall(t, repo, "task", check, nil)
	if strings.Contains(result, "apply_fix") || !strings.Contains(result, "propose_fix") || !strings.Contains(result, "project changed") {
		t.Fatal(result)
	}
	open(daily)
	shows(t, &m, "Previous conflict fix", "x update fix")
	typeText(&m, "v")
	shows(t, &m, "Previous conflict fix", "project changed")
	press(&m, tea.KeyEsc)
	typeText(&m, "a")
	inspect(1, 1)
	typeText(&m, "x")
	work(t, repo)
	open(daily)
	shows(t, &m, "Proposed conflict fix", "Kept weekly and added daily")
	typeText(&m, "d")
	shows(t, &m, "+weekly, daily")
	press(&m, tea.KeyEsc)
	typeText(&m, "a")
	work(t, repo)
	inspect(2, 0)
	if git(t, repo, "show", "main:README.md") != "weekly, daily" || git(t, repo, "status", "--porcelain") != "" {
		t.Fatal("unexpected project result")
	}
	result = reconnectAndCall(t, repo, "task", check, nil)
	if !strings.Contains(result, `"status":"complete"`) || !strings.Contains(result, "Kept weekly") {
		t.Fatal(result)
	}
	result = reconnectAndCall(t, repo, "history", check, nil)
	if !strings.Contains(result, "Kept weekly") || !strings.Contains(result, "reference") {
		t.Fatal(result)
	}
	var latest store.EventPage
	reconnectAndCall(t, repo, "events", args{"after": events.Cursor, "limit": 100}, &latest)
	completed := map[string]bool{}
	for _, e := range latest.Events {
		if e.Task == human || e.Sequence <= events.Cursor {
			t.Fatal(e)
		}
		if e.Kind == "task" && e.Status == "complete" {
			completed[e.Task] = true
		}
	}
	if !completed[daily] || !completed[guide] {
		t.Fatal(latest)
	}
}
