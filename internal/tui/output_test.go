package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func TestSelectedOutputFollowsPausesAndSwitchesTasks(t *testing.T) {
	m := Model{repo: t.TempDir(), width: 80, height: 25, order: []string{"a", "b"}, detail: true}
	for _, id := range m.order {
		m.snap.Tasks = append(m.snap.Tasks, store.Task{Parent: store.Parent{ID: id, Prompt: id, Status: "running"}})
	}
	a := tasklog.Open(m.repo, "a", "Work")
	defer a.Close()
	a.Write([]byte("one\n\x1b[31mtwo\x1b[0m\npartial\x1b]52;c;hidden\a"))
	m.refreshOutput()
	view := m.detailView(80, 20)
	if !strings.Contains(view, "Live output") || !strings.Contains(view, "partial") || strings.Contains(view, "hidden") || strings.Contains(m.output, "\x1b") {
		t.Fatal(view)
	}
	key := func(k tea.KeyMsg) { model, _ := m.onDetailKey(k); m = model.(Model) }
	key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	key(tea.KeyMsg{Type: tea.KeyUp})
	a.Write([]byte(" continued"))
	m.refreshOutput()
	if strings.Contains(m.output, "continued") || !strings.Contains(m.outputView(80, 6), "paused") {
		t.Fatal(m.output)
	}
	key(tea.KeyMsg{Type: tea.KeyEnd})
	if !strings.Contains(m.output, "partial continued") {
		t.Fatal(m.output)
	}
	key(tea.KeyMsg{Type: tea.KeyEsc})
	m.cursor = 1
	m.openDetail()
	if strings.Contains(m.View(), "partial") || !strings.Contains(m.View(), "Waiting for command output") {
		t.Fatal(m.View())
	}
}
