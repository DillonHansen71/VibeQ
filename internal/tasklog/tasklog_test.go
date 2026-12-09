package tasklog

import (
	"os"
	"strings"
	"testing"
)

func TestRotationAndIsolation(t *testing.T) {
	repo := t.TempDir()
	w := Open(repo, "first", "UI · Work")
	w.Write([]byte(strings.Repeat("x", segmentSize*2) + "last output"))
	w.Close()
	w = Open(repo, "first", "Review")
	w.Write([]byte("reviewed"))
	w.Close()
	got, err := Tail(repo, "first")
	if err != nil || len(got) != tailSize || !strings.HasSuffix(got, "last output\n── Review ──\nreviewed") {
		t.Fatalf("unexpected tail length %d: %v", len(got), err)
	}
	path, _ := filename(repo, "first")
	for _, name := range []string{path, path + ".1"} {
		info, err := os.Stat(name)
		if err != nil || info.Size() > segmentSize || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("unexpected log segment: %v %v", info, err)
		}
	}
	if other, err := Tail(repo, "second"); err != nil || other != "" {
		t.Fatalf("unrelated output: %q %v", other, err)
	}
	if _, err := Tail(repo, "../first"); err == nil {
		t.Fatal("invalid task ID accepted")
	}
}
