package gitx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/paths"
)

func TestPrepareLandingOnlyTreatsUnmergedFilesAsAConflict(t *testing.T) {
	repo := t.TempDir()
	call := func(args ...string) string {
		t.Helper()
		result, err := run(git(repo, args...))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	write := func(data string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "file with spaces"), []byte(data+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		call("add", "file with spaces")
		call("commit", "-m", data)
		return call("rev-parse", "HEAD")
	}
	call("init", "-b", "main")
	base := write("before")
	candidate := write("proposed")
	call("switch", "-c", "target", base)
	target := write("another version")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(`#!/bin/sh
case " $* " in
  *" cherry-pick --no-edit "*)
     case "$TEST_PICK" in
       io) echo 'could not write new index' >&2; exit 128 ;;
       old) case " $* " in *" --empty=drop "*) exit 129 ;; esac ;;
     esac ;;
esac
exec "$VIBEQ_REAL_GIT" "$@"
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIBEQ_REAL_GIT", real)
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, mode := range []string{"io", "old", "current"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("TEST_PICK", mode)
			wt := paths.Worktree(repo, "merge-"+mode)
			defer RemoveWorktree(repo, wt)
			_, err := PrepareLanding(repo, base, candidate, target, wt)
			if mode == "io" {
				if err == nil || errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "could not write new index") {
					t.Fatal(err)
				}
				return
			}
			var conflict *Conflict
			if !errors.As(err, &conflict) || !errors.Is(err, ErrConflict) || len(conflict.Paths) != 1 || conflict.Paths[0] != "file with spaces" {
				t.Fatal(err)
			}
			if got := call("rev-parse", "HEAD"); got != target {
				t.Fatalf("target moved to %s", got)
			}
		})
	}
}

func TestVerifyResolutionRefusesExtraParentsAndLeftoverMarkers(t *testing.T) {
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
	call("commit", "--allow-empty", "-m", "base")
	tip := call("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "file"), []byte("<<<<<<< mine\na\n=======\nb\n>>>>>>> theirs\n"), 0644); err != nil {
		t.Fatal(err)
	}
	call("add", "file")
	call("commit", "-m", "unresolved")
	markers := call("rev-parse", "HEAD")
	merge := call("commit-tree", tip+"^{tree}", "-p", tip, "-p", markers, "-m", "two parents")
	for _, candidate := range []string{merge, markers} {
		if err := VerifyResolution(repo, tip, candidate); err == nil {
			t.Errorf("accepted %s", candidate)
		}
	}
}
