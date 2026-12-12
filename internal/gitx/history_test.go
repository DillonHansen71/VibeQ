package gitx

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestChangedPathsMatchRequestedCommitPairs(t *testing.T) {
	repo := t.TempDir()
	call := func(args ...string) string {
		t.Helper()
		out, err := run(git(repo, args...))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	call("init", "-b", "main")
	call("commit", "--allow-empty", "-m", "first")
	first := call("rev-parse", "HEAD")
	add := func(name string) string {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("contents"), 0600); err != nil {
			t.Fatal(err)
		}
		call("add", "--", name)
		call("commit", "-m", "add")
		return call("rev-parse", "HEAD")
	}
	second := add("first file.txt")
	// A name identical to a header must stay a path.
	unusual := second + " " + first
	third := add(unusual)
	fourth := add("tab\tline\nbreak")
	pairs := []RevisionRange{{first, second}, {second, third}, {first, third}, {fourth, third}, {fourth, fourth}, {second, strings.Repeat("1", 40)}, {strings.Repeat("1", 40), first}, {"--help", third}, {first, second}}
	got := ChangedPaths(t.Context(), repo, pairs)
	if len(got) != 8 {
		t.Fatal(got)
	}
	for i, want := range [][]string{{"first file.txt"}, {unusual}, {unusual, "first file.txt"}, {"tab\tline\nbreak"}, {}} {
		item, ok := got[pairs[i]]
		if !ok || item.Incomplete || !slices.Equal(item.Files, want) {
			t.Fatalf("%d: got %+v want %q", i, item, want)
		}
	}
	for _, key := range pairs[5:8] {
		if !got[key].Incomplete {
			t.Fatal("missing data treated as empty", key)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !ChangedPaths(ctx, repo, pairs)[pairs[0]].Incomplete {
		t.Fatal("missing cancellation")
	}
}
