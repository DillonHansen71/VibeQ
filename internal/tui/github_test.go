package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
	"vibeq/internal/testutil"
	"vibeq/internal/tui"
)

func TestGitHubRefreshKeepsSelection(t *testing.T) {
	repo := initRepo(t)
	bin := t.TempDir()
	fake := `#!/bin/sh
set -eu
test "$4" = graphql
grep -q '"number":23'
cat <<'JSON'
{"data":{"repository":{"pullRequest":{
 "number":23,"title":"Email choices","url":"https://github.com/demo/example/pull/23",
 "state":"OPEN","reviewDecision":"CHANGES_REQUESTED","mergeable":"MERGEABLE",
 "headRefName":"fix","baseRefName":"main","headRefOid":"1111111111111111111111111111111111111111",
 "comments":{"nodes":[{"author":{"login":"sam"},"body":"Keep older preferences"}]}
}}}}
JSON
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.InsertParent(store.Parent{ID: "p", Prompt: "Email preferences", Status: "backlog", TargetBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"23", "26"} {
		if err = st.LinkReview("p", "https://github.com/demo/example/pull/"+n, "open"); err != nil {
			t.Fatal(err)
		}
	}
	m := tui.New(repo)
	submit(&m, "/prs")
	press(&m, tea.KeyDown)
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if cmd == nil || !strings.Contains(next.View(), "Checking GitHub") {
		t.Fatal(next.View())
	}
	next, _ = next.Update(cmd())
	m = next.(tui.Model)
	if !strings.Contains(m.View(), "GitHub #23 · changes requested") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	typeText(&m, "v")
	if !strings.Contains(m.View(), "Keep older preferences") || !strings.Contains(m.View(), "fix → main") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if cmd == nil {
		t.Fatal(next.View())
	}
	next, _ = next.Update(tea.KeyMsg{Type: tea.KeyDown})
	next, _ = next.Update(cmd())
	if strings.Contains(next.View(), "Keep older preferences") || !strings.Contains(next.View(), "> open · https://github.com/demo/example/pull/26") {
		t.Fatal(next.View())
	}
}

func hostedRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := initRepo(t)
	remote := testutil.GitHub(t, repo)
	cfg := config.Default()
	cfg.Commands.Work = []string{"sh", "-ec", "echo teal > colors"}
	cfg.Commands.Rework = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in *"Keep the previous default and support violet"*) echo violet > colors ;; *) exit 1 ;; esac`}
	cfg.Commands.Plan = []string{"sh", "-c", "echo plan"}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	return repo, remote
}

func TestChooseGitHubAndApproveOnlyDisplayedRevision(t *testing.T) {
	repo, remote := hostedRepo(t)
	m := tui.New(repo)
	check := func(want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(m.View(), s) {
				t.Fatalf("missing %q in\n%s", s, m.View())
			}
		}
	}
	submit(&m, "/deliver")
	check("Finish when the GitHub pull requests open", "Wait for verified GitHub merges")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	check("fixture/project", "Next · Open PRs")
	submit(&m, "Private theme request")
	typeText(&m, "Keep this local")
	press(&m, tea.KeyCtrlS)
	work(t, repo)
	first := state(t, repo)
	if first.Tasks[1].Delivery != "" {
		t.Fatal("one-time choice leaked")
	}
	submit(&m, "/inbox")
	check("Publish PR", "Private theme request")
	press(&m, tea.KeyEnter)
	check("Open a pull request on fixture/project into main?", "Update colors", "u review publication")
	typeText(&m, "m")
	typeText(&m, "a")
	if p := state(t, repo).Tasks[0].Publications[0]; p.State != "ready" {
		t.Fatal(p)
	}
	typeText(&m, "u")
	check("Enter publish on GitHub", "Update colors", "vibeq/", "Added colors")
	send(&m, tea.WindowSizeMsg{Width: 42, Height: 10})
	press(&m, tea.KeyEnd)
	check("The target branch", "unchanged.", "Esc")
	press(&m, tea.KeyHome)
	check("Open a pull request on GitHub?")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	if p := state(t, repo).Tasks[0].Publications[0]; p.State != "ready" {
		t.Fatal(p)
	}
	typeText(&m, "u")
	press(&m, tea.KeyEnter)
	check("All caught up")
	work(t, repo)
	m = tui.New(repo)
	submit(&m, "/prs")
	check("GitHub #1", "checks passed")
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	check("Keep the previous default", "e ask for revision")
	typeText(&m, "e")
	press(&m, tea.KeyTab)
	check("Keep the previous default", "Enter ask for revision")
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	check("PRs opened")
	if got := state(t, repo).Tasks[0]; got.Status != "published" || got.LandingCommit != "" {
		t.Fatal(got)
	}
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	typeText(&m, "e")
	press(&m, tea.KeyTab)
	typeText(&m, " and support violet")
	press(&m, tea.KeyEnter)
	check("Revision queued")
	work(t, repo)
	next := state(t, repo)
	if len(next.Inbox()) != 1 || next.Inbox()[0].Kind != "publish" || next.Inbox()[0].Candidate == first.Inbox()[0].Candidate {
		t.Fatal(next.Inbox())
	}
	if git(t, remote, "show", "vibeq/"+next.Tasks[0].ID+":colors") != "teal" {
		t.Fatal("revision published early")
	}
	draft := next.Tasks[0].Publications[0]
	m = tui.New(repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	check("x set revision aside")
	typeText(&m, "x")
	check("Set this revision aside?")
	send(&m, tea.WindowSizeMsg{Width: 37, Height: 10})
	press(&m, tea.KeyEnd)
	check(draft.PublishedCommit[:12])
	press(&m, tea.KeyHome)
	check("Set this revision aside?")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	if got := state(t, repo).Tasks[0]; got.CandidateCommit != draft.Candidate {
		t.Fatal("cancel discarded edits")
	}
	typeText(&m, "x")
	press(&m, tea.KeyEnter)
	work(t, repo)
	back := state(t, repo).Tasks[0]
	if back.Status != "published" || back.CandidateCommit != draft.PublishedCommit || back.BaseCommit != draft.PublishedBase {
		t.Fatal(back.Publications)
	}
	if git(t, repo, "rev-parse", "refs/vibeq/versions/"+draft.WorkID+"/"+draft.Candidate) != draft.Candidate {
		t.Fatal("lost the proposed draft")
	}
	if git(t, remote, "rev-parse", draft.Branch()) != draft.PublishedCommit {
		t.Fatal("changed the host")
	}
}

func publishedReview(t *testing.T) (string, string, string) {
	t.Helper()
	repo, remote := hostedRepo(t)
	m := tui.New(repo)
	submit(&m, "/deliver")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	submit(&m, "Private theme request")
	work(t, repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "u")
	press(&m, tea.KeyEnter)
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "published" {
		t.Fatal(task)
	}
	return repo, remote, task.ID
}

func reviewAsync(t *testing.T, m *tui.Model, key rune) func() {
	t.Helper()
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	if cmd == nil {
		t.Fatalf("missing command for %c in %s", key, next.View())
	}
	*m = next.(tui.Model)
	return func() { result, _ := m.Update(cmd()); *m = result.(tui.Model) }
}

func TestReviewOutsideEditsWithKeys(t *testing.T) {
	repo, remote, id := publishedReview(t)
	peer := filepath.Join(t.TempDir(), "peer")
	git(t, repo, "clone", "--branch", "vibeq/"+id, remote, peer)
	if err := os.WriteFile(filepath.Join(peer, "colors"), []byte("indigo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, peer, "commit", "-am", "edit color")
	git(t, peer, "push", "origin", "HEAD:refs/heads/vibeq/"+id)
	head := git(t, peer, "rev-parse", "HEAD")
	git(t, remote, "update-ref", "refs/pull/1/head", head)
	m := tui.New(repo)
	check := func(text string) {
		t.Helper()
		if !strings.Contains(m.View(), text) {
			t.Fatalf("missing %q in\n%s", text, m.View())
		}
	}
	submit(&m, "/prs")
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	reviewAsync(t, &m, 'g')()
	check("d preview edits")
	check("branch changed outside VibeQ")
	late := reviewAsync(t, &m, 'd')
	press(&m, tea.KeyEsc)
	late()
	check("Enter view feedback")
	press(&m, tea.KeyEnter)
	reviewAsync(t, &m, 'd')()
	check("Outside edits")
	check("+indigo")
	check("-teal")
	press(&m, tea.KeyEsc)
	typeText(&m, "r")
	check("Trust outside edits")
	check(head)
	check("can run code on this computer")
	send(&m, tea.WindowSizeMsg{Width: 42, Height: 10})
	check("Project checks can run code")
	press(&m, tea.KeyEnd)
	check("No changes will be sent to GitHub.")
	press(&m, tea.KeyHome)
	check("Trust outside edits")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	if p := state(t, repo).Tasks[0].Publications[0]; p.State != "changed" {
		t.Fatal(p)
	}
	typeText(&m, "r")
	press(&m, tea.KeyEnter)
	if p := state(t, repo).Tasks[0].Publications[0]; p.State != "rechecking" || p.Revision != head {
		t.Fatal(p)
	}
	work(t, repo)
	if task := state(t, repo).Tasks[0]; task.Status != "published" || task.CandidateCommit != head {
		t.Fatal(task)
	}
}

func TestMergeOnlyDisplayedPullRequest(t *testing.T) {
	repo, remote, id := publishedReview(t)
	before := git(t, repo, "rev-parse", "main")
	m := tui.New(repo)
	check := func(want string) {
		t.Helper()
		if !strings.Contains(m.View(), want) {
			t.Fatalf("missing %q in\n%s", want, m.View())
		}
	}
	submit(&m, "/prs")
	press(&m, tea.KeyEnter)
	typeText(&m, "p")
	press(&m, tea.KeyEnter)
	typeText(&m, "m")
	check("Waiting for a GitHub review")
	approve := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(remote, "fixture", name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	approve("1.approved")
	reviewAsync(t, &m, 'g')()
	check("Ready to merge on GitHub")
	typeText(&m, "m")
	check("Merge fixture/project #1 into main?")
	check("> Merge commit")
	press(&m, tea.KeyDown)
	check("> Squash")
	send(&m, tea.WindowSizeMsg{Width: 42, Height: 10})
	check("> Squash")
	press(&m, tea.KeyEnd)
	check("> Squash")
	check("Rebase")
	press(&m, tea.KeyHome)
	check("Merge fixture/project #1 into main?")
	checkPanelSize(t, &m)
	press(&m, tea.KeyEsc)
	if got := state(t, repo).Tasks[0].Publications[0]; got.State != "watching" {
		t.Fatal(got)
	}
	typeText(&m, "m")
	approve("1.blocked")
	if _, err := engine.RefreshReviews(t.Context(), repo, id, ""); err != nil {
		t.Fatal(err)
	}
	press(&m, tea.KeyEnter)
	check("link changed")
	if got := state(t, repo).Tasks[0].Publications[0]; got.State != "watching" {
		t.Fatal(got)
	}
	press(&m, tea.KeyEsc)
	if err := os.Remove(filepath.Join(remote, "fixture", "1.blocked")); err != nil {
		t.Fatal(err)
	}
	reviewAsync(t, &m, 'g')()
	typeText(&m, "m")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	if got := state(t, repo).Tasks[0].Publications[0]; got.State != "merging" || got.MergeMethod != "squash" || got.MergeBase != before {
		t.Fatal(got)
	}
	work(t, repo)
	got := state(t, repo).Tasks[0]
	if got.Status != "complete" || got.Publications[0].State != "merged" || got.LandingCommit != "" || git(t, repo, "rev-parse", "main") != before || git(t, remote, "show", "main:colors") != "teal" {
		t.Fatal(got)
	}
}

func TestWaitForGitHubShowsActionWhenReady(t *testing.T) {
	repo, remote := hostedRepo(t)
	m := tui.New(repo)
	submit(&m, "/deliver")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	submit(&m, "Try a new palette")
	work(t, repo)
	submit(&m, "/inbox")
	press(&m, tea.KeyEnter)
	typeText(&m, "u")
	press(&m, tea.KeyEnter)
	work(t, repo)
	before := state(t, repo)
	if len(before.Inbox()) != 0 || before.Tasks[0].Status != "review" {
		t.Fatal(before.Inbox())
	}
	if err := os.WriteFile(filepath.Join(remote, "fixture", "1.approved"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.RefreshReviews(t.Context(), repo, before.Tasks[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	after := state(t, repo)
	if len(after.Inbox()) != 1 || after.Inbox()[0].Action != "merge_github" || after.Inbox()[0].TargetCommit != after.Tasks[0].BaseCommit {
		t.Fatal(after.Inbox())
	}
	m = tui.New(repo)
	submit(&m, "/inbox")
	if !strings.Contains(m.View(), "Merge PR") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "m review GitHub merge") {
		t.Fatal(m.View())
	}
	typeText(&m, "m")
	if !strings.Contains(m.View(), "Merge fixture/project #1 into main?") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	work(t, repo)
	if got := state(t, repo); got.Tasks[0].Status != "complete" || len(got.Inbox()) != 0 {
		t.Fatal(got.Tasks[0].Publications)
	}
}
