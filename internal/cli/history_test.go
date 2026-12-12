package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/testutil"
)

func TestHistoryFiltersAndLandingFiles(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Acceptance = []string{"grep", "-q", "daily", "email schedule.txt"}
	cfg.Commands.Plan = []string{"echo", "add the file"}
	cfg.Commands.Work = []string{"sh", "-ec", `echo "VIBEQ_SUMMARY=Added delivery options.";echo "PRIVATE_LOG";echo daily > "email schedule.txt"`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := cmd("submit", "--branch", "main", "--from", "Grok Bot", "Notification settings\nRemember the selection after restarting")
	cmd("worker", "--once")
	git(t, repo, "switch", "main")
	if err := os.WriteFile(filepath.Join(repo, "unrelated.txt"), []byte("unrelated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "unrelated.txt")
	git(t, repo, "commit", "-m", "unrelated")
	cmd("merge", id)
	cmd("worker", "--once")
	cmd("submit", "--branch", "main", "--backlog", "Save settings")
	out := cmd("history", "--json", "--from", "grok", "--file", "schedule", "--branch", "MAIN", "--since", "2001-01-01", "--before", "2099-01-01", "restarting")
	var got []store.HistoryEntry
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != id || len(got[0].Files) != 1 || got[0].Files[0] != "email schedule.txt" || got[0].FilesIncomplete || len(got[0].Approvals) != 1 || got[0].Approvals[0].By != "Local user" || strings.Contains(out, "PRIVATE_LOG") {
		t.Fatal(out)
	}
	if result := cmd("history", "--by", got[0].Assignee, "--area", "decisions", "Local user"); !strings.Contains(result, id) || !strings.Contains(result, "Approved") {
		t.Fatal(result)
	}
	if result := cmd("history", "--area", "checks", "passed"); !strings.Contains(result, id) {
		t.Fatal(result)
	}
	if result := cmd("history", "--file", "unrelated"); !strings.Contains(result, "No matching") {
		t.Fatal(result)
	}
	for _, args := range [][]string{{"--since", "invalid"}, {"--before", "today"}, {"--before", "2026-01-01", "--since", "2026-12-01"}, {"--area", "no-such-area"}} {
		if cli.Run(append([]string{"--repo", repo, "history"}, args...)) == 0 {
			t.Fatal("accepted", args)
		}
	}
}

func TestHostedFollowupsKeepDestinationAndBothLinks(t *testing.T) {
	repo := initRepo(t)
	testutil.GitHub(t, repo)
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	first := cmd("submit", "--branch", "main", "--deliver", "review", "--backlog", "Settings")
	args := []string{"submit", "--follow-up", first, "--from", "Team", "--request-id", "repeat", "--after", first, "Explain weekly"}
	second := cmd(args...)
	if retry := cmd(args...); retry != second {
		t.Fatal("retried follow-up duplicated")
	}
	s := snap(t, repo)
	if len(s.Tasks) != 2 || len(s.Tasks[0].Related) != 1 || len(s.Tasks[1].Related) != 1 {
		t.Fatal(s.Tasks)
	}
	fresh := s.Tasks[1]
	if fresh.FollowUp != first || fresh.Delivery != "review" || fresh.Project != "fixture/project" || fresh.TargetBranch != "main" || len(fresh.WaitingOn()) != 1 {
		t.Fatal(fresh)
	}
	if got := cmd("show", first); !strings.Contains(got, "Follow-up "+second) || !strings.Contains(got, "Explain weekly") {
		t.Fatal(got)
	}
	if got := cmd("show", second); !strings.Contains(got, "Original "+first) {
		t.Fatal(got)
	}
	if got := cmd("history", second); !strings.Contains(got, first) || !strings.Contains(got, second) {
		t.Fatal(got)
	}
	for _, test := range [][]string{{"--follow-up", first, "--deliver", "local"}, {"--follow-up", first, "--branch", "other"}, {"--follow-up", "missing"}} {
		if cli.Run(append(append([]string{"--repo", repo, "submit"}, test...), "task")) == 0 {
			t.Fatal("accepted", test)
		}
	}
	git(t, repo, "remote", "set-url", "origin", "https://github.com/other/project.git")
	if cli.Run([]string{"--repo", repo, "submit", "--follow-up", first, "try again"}) == 0 {
		t.Fatal("changed GitHub owner")
	}
	if len(snap(t, repo).Tasks) != 2 {
		t.Fatal("saved rejected follow-up")
	}
}

func TestReadOnlyDiscussionReference(t *testing.T) {
	repo := initRepo(t)
	st, err := store.Open(repo)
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
	must(st.InsertParent(store.Parent{ID: "one", TargetBranch: "main", Status: "running", Prompt: "App choices"}))
	must(st.OpenInput(store.InputRequest{ParentID: "one", Phase: "work", BlockedTransition: "work", Evidence: "PRIVATE"}))
	inputs, err := st.ListOpenInputs()
	must(err)
	must(st.Answer(inputs[0], store.Turn{Role: "assistant", Message: "Keep the default?", Proposal: "Keep daily", Action: "retry"}, false))
	ref, err := st.EventCursor()
	must(err)
	number := strconv.FormatInt(ref, 10)
	for _, args := range [][]string{{"discussion", number}, {"discussion", "--json", "#" + number}, {"history", "--area", "decisions", "#" + number}} {
		text := commandOutput(t, repo, args...)
		if !strings.Contains(text, "Keep daily") || strings.Contains(text, "PRIVATE") {
			t.Fatal(text)
		}
	}
	if cli.Run([]string{"--repo", repo, "accept", number}) == 0 {
		t.Fatal("timeline number accepted")
	}
	if len(snap(t, repo).Inbox()) != 1 {
		t.Fatal("lookup changed the question")
	}
}
