package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Stand in for gh in a temporary directory. These tests never contact a
// remote repository, require a login or consult the user's CLI settings.
func fakeCLI(t *testing.T, script string) Client {
	t.Helper()
	dir := t.TempDir()
	program := "#!/bin/sh\nset -eu\ntest \"$1\" = api\ntest \"$2\" = --hostname\ntest \"$3\" = github.com\nshift 3\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("GH_TOKEN", "test-token-never-print")
	return Client{Dir: dir}
}

func TestRecognizeGitHubLinksAndRemotes(t *testing.T) {
	for _, raw := range []string{"https://github.com/Team/my-app.git", "git@github.com:Team/my-app.git", "ssh://git@github.com/Team/my-app/"} {
		if got, err := Project(raw); err != nil || got != "Team/my-app" {
			t.Fatal(got, err)
		}
	}
	for _, raw := range []string{"https://notgithub.com/a/b.git", "https://github.com.evil/a/b", "https://github.com@other/a/b", "file://host/repo", "git@github.com:org/repo/child", "https://github.com/../x", "https://github.com/example/..", "https://github.com/example/repo?token=do-not-print"} {
		if name, err := Project(raw); err == nil || strings.Contains(err.Error(), "do-not-print") {
			t.Fatal(name, err)
		}
	}
	for _, raw := range []string{"https://github.com/team/repo/pull/-1", "https://github.com/team/repo/pull/7/commits", "http://github.com/team/repo/pull/3", "https://github.com/team%2Frepo/pull/3", "https://token@github.com/team/repo/pull/1", "https://github.com/team/repo/pull/0", "https://github.com.example.com/team/repo/pull/42"} {
		if _, err := ParseLink(raw); err == nil {
			t.Fatal(raw)
		}
	}
	ref, err := ParseLink("https://github.com/team/repo/pull/42/?tracking=test#discussion")
	if err != nil || ref.Project != "team/repo" || ref.Number != 42 || ref.URL() != "https://github.com/team/repo/pull/42" {
		t.Fatal(ref, err)
	}
}

func TestReadReview(t *testing.T) {
	c := fakeCLI(t, `test "$1" = graphql
test "$2" = --method && test "$3" = POST
test "$4" = --input && test "$5" = -
cat > request
cat <<'JSON'
{"data":{"repository":{"pullRequest":{
 "number":24,"title":"Improve \u001bsettings\u202e","url":"https://github.com/team/repo/pull/24",
 "state":"OPEN","isDraft":false,"reviewDecision":"CHANGES_REQUESTED","mergeable":"CONFLICTING",
 "headRefName":"theme","baseRefName":"main","headRefOid":"1111111111111111111111111111111111111111",
 "commits":{"nodes":[{"commit":{"oid":"1111111111111111111111111111111111111111","statusCheckRollup":{
  "state":"FAILURE","contexts":{"totalCount":4,"nodes":[{"name":"unit","status":"COMPLETED","conclusion":"FAILURE"},{"name":"skip","status":"COMPLETED","conclusion":"SKIPPED"},{"context":"build","state":"ERROR"},{"name":"lint","status":"IN_PROGRESS"}]}
 }}}]},
 "comments":{"nodes":[{"author":{"login":"alex"},"body":"I like this","createdAt":"2026-01-01T00:00:00Z"}]},
 "latestReviews":{"nodes":[{"author":{"login":"pat"},"state":"CHANGES_REQUESTED","body":"See inline comments","createdAt":"2026-01-02T00:00:00Z"}]},
 "reviewThreads":{"nodes":[
  {"isResolved":true,"comments":{"nodes":[{"body":"done"}]}},
  {"isOutdated":true,"comments":{"nodes":[{"body":"stale"}]}},
  {"path":"src/settings.go","comments":{"nodes":[{"author":{"login":"pat"},"body":"Keep\tmy choice\nplease","createdAt":"2026-01-03T00:00:00Z"}]}}
 ]}
}}}}
JSON`)
	r, err := c.Read(t.Context(), Reference{"team/repo", 24})
	if err != nil {
		t.Fatal(err)
	}
	if r.Summary() != "GitHub #24 · changes requested · conflict · checks failed" || r.Title != "Improve settings" || len(r.Feedback) != 3 || r.Feedback[0].Body != "Keep my choice please" || r.Feedback[0].File != "src/settings.go" || r.CheckCount != 4 || strings.Join(r.Failing, ",") != "unit,build" {
		t.Fatalf("%+v", r)
	}
	var req struct {
		Query     string
		Variables struct {
			Name, Owner string
			Number      int
		}
	}
	b, err := os.ReadFile(filepath.Join(c.Dir, "request"))
	if err != nil || json.Unmarshal(b, &req) != nil || req.Query != pullQuery || req.Variables.Owner != "team" || req.Variables.Name != "repo" || req.Variables.Number != 24 {
		t.Fatal(err)
	}
}

func TestRecoverLostCreate(t *testing.T) {
	c := fakeCLI(t, `
case "$1" in
  'repos/org/project/pulls?head=org%3Avibeq%2Ftask&per_page=2&state=all')
    if test -e published; then
       echo '[{"number":4,"head":{"ref":"vibeq/task","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","repo":{"full_name":"org/project"}},"base":{"ref":"main"}}]'
    else
       echo '[]'
    fi ;;
  'repos/org/project/pulls')
    test "$2" = --method && test "$3" = POST
    cat > payload
    echo create >> published
    echo "$GH_TOKEN" >&2
    exit 1 ;;
  *) exit 5 ;;
esac`)
	pushes := 0
	create := func(sha string) (Reference, error) {
		return c.FindOrCreate(t.Context(), "org/project", "main", "vibeq/task", sha, `Title "literal"`, "Keep $PATH and @notes", func() error {
			pushes++
			return nil
		})
	}
	sha := strings.Repeat("a", 40)
	if _, err := create(sha); err == nil || strings.Contains(err.Error(), "test-token") {
		t.Fatal(err)
	}
	got, err := create(sha)
	if err != nil || got.Number != 4 {
		t.Fatal(got, err)
	}
	if _, err := create(strings.Repeat("b", 40)); err == nil {
		t.Fatal("reused a review for another revision")
	}
	if pushes != 1 {
		t.Fatalf("retry pushed to an existing or closed review %d times", pushes-1)
	}
	if b, err := os.ReadFile(filepath.Join(c.Dir, "published")); err != nil || string(b) != "create\n" {
		t.Fatal(string(b), err)
	}
	var sent struct{ Title, Base, Head, Body string }
	b, err := os.ReadFile(filepath.Join(c.Dir, "payload"))
	if err != nil || json.Unmarshal(b, &sent) != nil || sent.Body != "Keep $PATH and @notes" || sent.Base != "main" || sent.Head != "vibeq/task" || sent.Title != `Title "literal"` {
		t.Fatal(string(b), err)
	}
}

func TestLimitedRead(t *testing.T) {
	b := limitedBuffer{remaining: 3}
	if n, err := bytes.NewBufferString("abcdef").WriteTo(&b); n != 6 || err != nil || !b.overflow || b.data.String() != "abc" {
		t.Fatal(n, err, b)
	}
	c := fakeCLI(t, "echo 'gh: 401' >&2; exit 1")
	if _, err := c.Read(t.Context(), Reference{"a/b", 1}); err == nil || !strings.Contains(err.Error(), "sign in") {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := c.Read(t.Context(), Reference{"a/b", 1}); err == nil || !strings.Contains(err.Error(), "install") {
		t.Fatal(err)
	}
	if _, err := c.Read(t.Context(), Reference{"../", 1}); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestMergeRequiresReadyStatusAndExactHead(t *testing.T) {
	sha := strings.Repeat("a", 40)
	ok := Review{State: "open", BaseCommit: strings.Repeat("b", 40), HeadCommit: sha, MergeState: "clean", Mergeable: "mergeable", Checks: "passed"}
	if v := ok.MergeBarrier(); v != "" {
		t.Fatal(v)
	}
	for name, change := range map[string]func(*Review){
		"draft":    func(r *Review) { r.Draft = true },
		"fork":     func(r *Review) { r.Fork = true },
		"pending":  func(r *Review) { r.Checks = "pending" },
		"failed":   func(r *Review) { r.Checks = "failed" },
		"approval": func(r *Review) { r.Decision = "review_required" },
		"changes":  func(r *Review) { r.Decision = "changes_requested" },
		"conflict": func(r *Review) { r.Mergeable = "conflicting" },
		"stale":    func(r *Review) { r.MergeState = "behind" },
		"unknown":  func(r *Review) { r.MergeState = "" },
		"blocked":  func(r *Review) { r.MergeState = "blocked" },
		"missing":  func(r *Review) { r.BaseCommit = "" },
	} {
		r := ok
		change(&r)
		if r.MergeBarrier() == "" {
			t.Errorf("accepted %s", name)
		}
	}
	c := fakeCLI(t, `
test "$1" = repos/team/app/pulls/17/merge
test "$2" = --method && test "$3" = PUT
test "$4" = --input && test "$5" = -
cat >request
echo '{"merged":true,"sha":"cccccccccccccccccccccccccccccccccccccccc"}'`)
	ref := Reference{"team/app", 17}
	for _, method := range []string{"merge", "squash", "rebase"} {
		if err := c.Merge(t.Context(), ref, sha, method); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(c.Dir, "request"))
		var sent map[string]string
		if err != nil || json.Unmarshal(b, &sent) != nil || sent["merge_method"] != method || sent["sha"] != sha || len(sent) != 2 {
			t.Fatal(string(b), err)
		}
	}
	if err := c.Merge(t.Context(), ref, sha, "auto"); err == nil {
		t.Fatal("unsupported method")
	}
	if err := c.Merge(t.Context(), ref, sha[:10], "merge"); err == nil {
		t.Fatal("partial head")
	}
}
