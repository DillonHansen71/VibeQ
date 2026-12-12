package tui

import (
	"fmt"
	"strings"
	"time"

	"vibeq/internal/github"
	"vibeq/internal/store"
)

// Keep a stable selection. A live worker can add newer events without
// moving the row a person is reading. Press g to see the latest ones.
type timelineState struct {
	task, title string
	keys        map[string]string
	events      []store.Event
	cursor      int
	all, more   bool
}

func (m *Model) openTimeline() {
	t := m.selected()
	if t == nil {
		return
	}
	h := &timelineState{task: t.ID, title: taskName(t.Prompt), keys: make(map[string]string)}
	for _, sub := range t.Subtasks {
		h.keys[sub.ID] = sub.Key
	}
	m.timeline = h
	m.flash = ""
	m.loadTimeline(true)
}

func (m *Model) loadTimeline(reset bool) {
	h := m.timeline
	var before int64
	if !reset && len(h.events) > 0 {
		before = h.events[len(h.events)-1].Sequence
	}
	st, err := store.Open(m.repo)
	var page store.EventPage
	if err == nil {
		page, err = st.Timeline(h.task, before, h.all)
		st.Close()
	}
	if err != nil {
		m.flash = err.Error()
		return
	}
	if reset {
		h.events = nil
		h.cursor = 0
	}
	h.events = append(h.events, page.Events...)
	h.more = page.HasMore
}

func (h *timelineState) questionRef() int64 {
	if h.cursor >= 0 && h.cursor < len(h.events) && h.events[h.cursor].Kind == "question" {
		return h.events[h.cursor].Sequence
	}
	return 0
}

func (m *Model) timelineKey(key string) {
	h := m.timeline
	switch key {
	case "enter":
		if ref := h.questionRef(); ref > 0 {
			m.openTranscript(h.task, ref)
		}
		return
	case "q", "esc", "t":
		m.timeline = nil
		return
	case "tab", "shift+tab":
		h.all = !h.all
		m.loadTimeline(true)
		return
	case "g", "ctrl+r":
		m.loadTimeline(true)
		return
	case "home":
		h.cursor = 0
	case "up", "k":
		h.cursor--
	case "down", "j":
		h.cursor++
	case "pgup":
		h.cursor -= max(1, m.height-7)
	case "pgdown":
		h.cursor += max(1, m.height-7)
	case "end":
		h.cursor = len(h.events) - 1
	default:
		return
	}
	if h.cursor >= len(h.events)-1 && h.more {
		m.loadTimeline(false)
	}
	h.cursor = max(0, min(h.cursor, len(h.events)-1))
}

func (h *timelineState) view(width, limit int) string {
	scope := "Highlights"
	if h.all {
		scope = "All steps"
	}
	title := titleStyle.Render(trunc("Timeline · "+scope+" · "+oneLine(outputText(h.title)), width))
	if limit <= 1 {
		return title
	}
	if len(h.events) == 0 {
		return title + "\n" + mutedStyle.Render(trunc("No timeline entries yet. Press l in the task for earlier activity.", width))
	}
	n := max(1, limit-2)
	start := max(0, min(h.cursor-n/2, len(h.events)-n))
	lines := []string{title}
	for i := start; i < min(len(h.events), start+n); i++ {
		e := h.events[i]
		when, _ := time.Parse(store.TimeLayout, e.At)
		layout := "02 Jan 15:04"
		if width < 55 {
			layout = "15:04"
		}
		if width >= 90 {
			layout = "02 Jan 2006 15:04:05"
		}
		name := e.Label()
		if key := h.keys[e.Subtask]; key != "" && e.Kind != "assignment" {
			name = oneLine(outputText(key)) + " · " + name
		}
		if e.Kind == "review" {
			if ref, err := github.ParseLink(e.Source); err == nil {
				name = strings.Replace(name, "Pull request", fmt.Sprintf("PR #%d", ref.Number), 1)
			}
		}
		icon := "·"
		switch e.Status {
		case "complete", "merged", "published", "passed", "approved", "resolved":
			icon = "✓"
		case "changed", "closed", "conflicting", "changes_requested", "open", "merge_pending", "ready":
			icon = "○"
		default:
			if strings.HasSuffix(e.Status, "failed") {
				icon = "!"
			}
		}
		cursor := "  "
		if i == h.cursor {
			cursor = "› "
		}
		line := trunc(cursor+when.Local().Format(layout)+"  "+icon+"  "+name, width)
		switch {
		case i == h.cursor:
			line = selStyle.Render(line)
		case icon == "!":
			line = badStyle.Render(line)
		case icon == "✓":
			line = okStyle.Render(line)
		case icon == "○":
			line = pendStyle.Render(line)
		}
		lines = append(lines, line)
	}
	if len(lines) < limit {
		e := h.events[h.cursor]
		when, _ := time.Parse(store.TimeLayout, e.At)
		detail := fmt.Sprintf("#%d · ", e.Sequence) + when.Local().Format("2 Jan 2006 · 15:04:05 MST")
		if e.Revision != "" {
			detail += " · " + shortHash(e.Revision)
		}
		if e.Kind == "review" {
			detail += " · " + oneLine(outputText(e.Source))
		}
		total := fmt.Sprint(len(h.events))
		if h.more {
			total += "+"
		}
		lines = append(lines, mutedStyle.Render(trunc(fmt.Sprintf("%d/%s · %s", h.cursor+1, total, detail), width)))
	}
	return strings.Join(lines, "\n")
}
