// Package testutil provides local fixtures shared by VibeQ's tests.
package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// GitHub creates an origin backed by a temporary bare repository. The git
// shim substitutes only the fixture URL, and GIT_ALLOW_PROTOCOL forbids
// network transports. The adjacent gh shim simulates pull request state.
func GitHub(t *testing.T, repo string) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, err := filepath.Abs("../testdata/github")
	if err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	for _, args := range [][]string{{"clone", "--bare", ".", remote}, {"remote", "add", "origin", "https://github.com/fixture/project.git"}} {
		cmd := exec.Command(real, append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	t.Setenv("VIBEQ_TEST_GIT", real)
	t.Setenv("VIBEQ_TEST_ORIGIN", remote)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(remote, "fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	return remote
}
