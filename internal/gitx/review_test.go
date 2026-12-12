package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/testutil"
)

func TestReviewPushDoesNotPublishPrivateHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	call := func(args ...string) string {
		t.Helper()
		out, err := run(gitBare(dir, append([]string{"-c", "user.name=Test", "-c", "user.email=test@local"}, args...)...))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "notes"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		call("add", "notes")
		call("commit", "-m", "Private request must stay local")
	}
	call("init", "-b", "main")
	write("hello")
	base := call("rev-parse", "HEAD")
	remote := testutil.GitHub(t, dir)
	const id = "abcd12345678"
	const project = "fixture/project"
	tip, err := FetchReviewBase(ctx, dir, project, "main", id)
	if err != nil || tip != base {
		t.Fatal(err, tip, base)
	}
	write("temporary private content")
	private := call("rev-parse", "HEAD")
	write("public wording")
	candidate := call("rev-parse", "HEAD")
	title, err := ReviewTitle(dir, base, candidate)
	if err != nil || title != "Update notes" {
		t.Fatal(title, err)
	}
	approved, err := PublicCandidate(dir, base, candidate, "", title)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := PublicCandidate(dir, base, approved, "", title)
	if err != nil || repeated != approved {
		t.Fatal(err, repeated, approved)
	}
	if out := call("show", "-s", "--format=%B", approved); out != title {
		t.Fatal(out)
	}
	publish := func(head, previous string) error {
		t.Helper()
		return PublishReview(ctx, dir, project, id, base, head, previous)
	}
	if err := publish(candidate, ""); err == nil {
		t.Fatal("pushed an intermediate commit")
	}
	for range 2 {
		if err := publish(approved, ""); err != nil {
			t.Fatal(err)
		}
	}
	res := func(name string) string {
		t.Helper()
		return call("--git-dir="+remote, "rev-parse", name)
	}
	if res("main") != base || res("vibeq/"+id) != approved || call("rev-parse", "HEAD") != candidate {
		t.Fatal("wrong branch advanced")
	}
	if err := gitBare(dir, "--git-dir="+remote, "cat-file", "-e", private).Run(); err == nil {
		t.Fatal("private intermediate commit reached GitHub")
	}
	write("follow up")
	next, err := PublicCandidate(dir, base, call("rev-parse", "HEAD"), approved, "Review update")
	if err != nil {
		t.Fatal(err)
	}
	if err := publish(next, ""); err == nil {
		t.Fatal("published without the expected old head")
	}
	if err := publish(next, approved); err != nil {
		t.Fatal(err)
	}
	if err := publish(approved, ""); err == nil || res("vibeq/"+id) != next {
		t.Fatal("stale retry replaced a newer revision")
	}
	if err := PublishReview(ctx, dir, project, "../main", base, approved, ""); err == nil {
		t.Fatal("malformed work ID")
	}
	if _, err := FetchReviewBase(ctx, dir, project, "main:refs/heads/other", id); err == nil {
		t.Fatal("accepted a refspec")
	}
	call("remote", "set-url", "--push", "origin", "https://github.com/other/place.git")
	if _, err := GitHubOrigin(dir); err == nil {
		t.Fatal("split origin")
	}
	call("remote", "set-url", "--push", "origin", "https://user:private@github.com/fixture/project.git")
	if _, err := GitHubOrigin(dir); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}
