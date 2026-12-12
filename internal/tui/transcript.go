package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
)

type discussionView struct {
	record store.Transcript
	offset int
}

func (m *Model) openTranscript(task string, ref int64) {
	if ref <= 0 {
		m.flash = "Choose a discussion number from the timeline."
		return
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	list, err := st.Transcripts(context.Background(), store.TranscriptQuery{Task: task, Reference: ref, Limit: 1})
	if err != nil {
		m.flash = err.Error()
		return
	}
	if len(list) == 0 {
		m.flash = "No recorded conversation for this event."
		return
	}
	m.flash = ""
	m.transcript = &discussionView{record: list[0]}
}

func (m *Model) findTranscript(value string) {
	if strings.TrimSpace(value) == "" {
		m.openHistory("", false)
		m.history.area = slices.Index(store.SearchAreas, store.DecisionSearch)
		m.history.filter("")
		return
	}
	n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(value), "#"), 10, 64)
	m.openTranscript("", n)
}

func (m Model) transcriptKey(key string) (tea.Model, tea.Cmd) {
	d := m.transcript
	switch key {
	case "esc", "q":
		m.transcript = nil
	case "g":
		m.openTranscript(d.record.Task, d.record.Reference)
	case "home":
		d.offset = 0
	case "end":
		d.offset = 1 << 30
	case "up", "k":
		d.offset = max(0, d.offset-1)
	case "down", "j":
		d.offset++
	case "pgup":
		d.offset = max(0, d.offset-max(1, m.height-6))
	case "pgdown":
		d.offset += max(1, m.height-6)
	}
	return m, nil
}

func (d *discussionView) view(width, height int) string {
	w := max(1, width)
	r := d.record
	when, _ := time.Parse(store.TimeLayout, r.UpdatedAt)
	heading := []string{
		masthead(fmt.Sprintf("Discussion #%d · %s", r.Reference, r.Status), w, false, 0),
		titleStyle.Render(oneLine(outputText(r.Title))),
		mutedStyle.Render(fmt.Sprintf("%s · %s · %s", r.Task, oneLine(outputText(r.Phase)), when.Local().Format("Jan 2 2006 · 15:04 MST"))),
		ruleStyle.Render(strings.Repeat("─", w)),
	}
	footer := []string{mutedStyle.Render(shortcutHint("Read only · ↑↓ scroll · g refresh · Esc back", w))}
	if w < 46 {
		footer = []string{mutedStyle.Render("↑↓ scroll · Esc back")}
	}
	return panel(w, height, heading, footer, func(limit int) []string {
		var lines []string
		add := func(text string) {
			clean := outputText(text)
			lines = append(lines, strings.Split(ansi.Hardwrap(ansi.Wordwrap(clean, w, ""), w, true), "\n")...)
		}
		for i, turn := range r.Turns {
			if i > 0 {
				lines = append(lines, "")
			}
			who := "Assistant"
			if turn.Role == "user" {
				who = "Local user"
				if turn.Actor != "" {
					who = "Bot · " + oneLine(outputText(turn.Actor))
				}
			}
			lines = append(lines, pendStyle.Render(who))
			add(turn.Message)
			if turn.Proposal != "" {
				prefix := "Proposed"
				if turn.Role == "user" {
					prefix = "Approved"
				}
				add(prefix + " · " + turn.Proposal)
			}
		}
		d.offset = min(d.offset, max(0, len(lines)-limit))
		return lines[d.offset:]
	})
}
