package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"vibeq/internal/paths"
)

func BenchmarkReopenProject(b *testing.B) {
	repo := b.TempDir()
	first, err := Open(repo)
	if err != nil {
		b.Fatal(err)
	}
	defer first.Close()
	for b.Loop() {
		st, err := Open(repo)
		if err != nil {
			b.Fatal(err)
		}
		if err := st.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSimultaneousFirstOpen(t *testing.T) {
	repo := t.TempDir()
	start := make(chan struct{})
	result := make(chan error, 16)
	for i := range cap(result) {
		go func() {
			<-start
			st, err := Open(repo)
			if err != nil {
				result <- fmt.Errorf("open: %w", err)
				return
			}
			err = st.InsertParent(Parent{ID: fmt.Sprint(i), Prompt: "New change", TargetBranch: "main", Status: "backlog"})
			st.Close()
			result <- err
		}()
	}
	close(start)
	for range cap(result) {
		if err := <-result; err != nil {
			t.Error(err)
		}
	}
	st, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if tasks, err := st.ListParents(); err != nil || len(tasks) != cap(result) {
		t.Fatalf("got %d requests: %v", len(tasks), err)
	}
	var integrity string
	if err := st.db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal(integrity, err)
	}
}

func TestDatabaseUsesLiteralProjectDirectory(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "what?about #20%26 café")
	first, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.InsertParent(Parent{ID: "new", Prompt: "Test", TargetBranch: "main", Status: "backlog"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.DB(repo)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(repo) {
		t.Fatalf("unexpected project files: %v (%v)", entries, err)
	}
	next, err := Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if _, err := next.GetParent("new"); err != nil {
		t.Fatal(err)
	}
}
