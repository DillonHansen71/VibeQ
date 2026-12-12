package tui

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func observedProject(t testing.TB) (Model, *store.Store) {
	t.Helper()
	repo := t.TempDir()
	if err := exec.Command("git", "-C", repo, "init", "-b", "main").Run(); err != nil {
		t.Fatal(err)
	}
	open := func() *store.Store {
		s, err := store.Open(repo)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	reader, writer := open(), open()
	return NewWithReader(repo, reader), writer
}

func TestIdlePollKeepsLiveOutputAndRemoteChanges(t *testing.T) {
	m, worker := observedProject(t)
	if err := worker.InsertParent(store.Parent{ID: "a", Prompt: "Add a message", Status: "running", TargetBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	m.readProject(true)
	if len(m.order) != 1 {
		t.Fatal(m.View())
	}
	before := m.selected()
	m.openDetail()
	if m.observedVersion == 0 {
		t.Fatal("no initial data version")
	}
	w := tasklog.Open(m.repo, "a", "Work")
	defer w.Close()
	w.Write([]byte("partial update"))
	m.readProject(true)
	if before != m.selected() || !strings.Contains(m.output, "partial update") {
		t.Fatal("expected fresh output without new snapshot", m.View())
	}
	if err := worker.SetStatus("a", "complete"); err != nil {
		t.Fatal(err)
	}
	m.readProject(true)
	if m.selected() == before || m.selected().Status != "complete" {
		t.Fatal(m.View())
	}
	m.detail = false
	m.setBoard(true)
	if len(m.board) != 5 || len(m.board[4].cards) != 1 {
		t.Fatal(m.View())
	}
}

func BenchmarkIdleProjectRefresh(b *testing.B) {
	m, worker := observedProject(b)
	for i := range 500 {
		if err := worker.InsertParent(store.Parent{ID: fmt.Sprint(i), Prompt: fmt.Sprintf("Improve settings %d", i), TargetBranch: "main", Status: "complete"}); err != nil {
			b.Fatal(err)
		}
	}
	m.setBoard(true)
	b.ResetTimer()
	for b.Loop() {
		m.readProject(true)
		m.advanceMeter()
		_ = m.View()
	}
}

func TestReceiptTracksTheApprovedChangeUntilItLands(t *testing.T) {
	for _, part := range []bool{false, true} {
		m, worker := observedProject(t)
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(worker.InsertParent(store.Parent{ID: "settings", Prompt: "Save the setting", Status: "merge_pending", TargetBranch: "main"}))
		want := "Save the setting"
		if part {
			must(worker.SetStatus("settings", "running"))
			must(worker.InsertSubtask(store.Subtask{ID: "one", ParentID: "settings", Key: "page", Status: "merge_pending"}))
			must(worker.InsertSubtask(store.Subtask{ID: "two", ParentID: "settings", Key: "data", Status: "merge_pending"}))
			want = "page · " + want
		}
		m.readProject(true)
		m.openInbox()
		m.openDetail()
		m.requestMerge()
		if m.flash != "Local merge requested · "+want {
			t.Fatal(m.View())
		}
		if part {
			must(worker.SetSubtaskStatus("two", "complete"))
			m.readProject(true)
			if !strings.Contains(m.flash, "requested") {
				t.Fatal("wrong sibling", m.View())
			}
			must(worker.SetSubtaskStatus("one", "complete"))
		} else {
			must(worker.SetStatus("settings", "complete"))
		}
		m.readProject(true)
		if m.flash != "Merged locally · "+want {
			t.Fatal(m.View())
		}
		m.clearNotice()
		if m.flash != "" {
			t.Fatal(m.View())
		}
	}
}
