package tui_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/alerts"
	"vibeq/internal/tui"
)

func TestFirstTimeDesktopAlertChoice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := initRepo(t)
	m := tui.New(repo)
	check := func(want ...string) {
		t.Helper()
		for _, text := range want {
			if !strings.Contains(m.View(), text) {
				t.Fatalf("want %s in\n%s", text, m.View())
			}
		}
	}
	mode := func(want alerts.Mode) {
		t.Helper()
		p, err := alerts.Read(repo)
		if err != nil || p.Mode != want {
			t.Fatal(p, err)
		}
	}
	submit(&m, "/notify")
	checkPanelSize(t, &m)
	check("Desktop alerts", "Current · Off", "Decisions only", "Decisions and completions", "counts")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEsc)
	mode(alerts.Off)
	submit(&m, "/notify")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	mode(alerts.Decisions)
	check("Desktop alerts · Decisions only")
	submit(&m, "/notify")
	check("> Decisions only")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	mode(alerts.All)
	submit(&m, "/notify")
	if runtime.GOOS == "linux" {
		fake := t.TempDir()
		t.Setenv("PATH", fake)
		if err := os.WriteFile(filepath.Join(fake, "notify-send"), []byte("#!/bin/sh\ntest \"$2\" = VibeQ\n"), 0700); err != nil {
			t.Fatal(err)
		}
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
		m = next.(tui.Model)
		if cmd == nil {
			t.Fatal("no sample")
		}
		send(&m, cmd())
		check("Sent a sample")
		mode(alerts.All)
	}
	press(&m, tea.KeyUp)
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	mode(alerts.Off)
}
