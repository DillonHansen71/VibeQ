package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/engine"
	"vibeq/internal/store"
)

type historyState struct {
	area        int
	partial     bool
	prsOnly     bool
	search      textinput.Model
	entries     []store.HistoryEntry
	results     []historyRow
	cursor      int
	returnFocus int
}

type historyRow struct {
	entry   store.HistoryEntry
	snippet string
	link    string
}

func (h *historyState) selectedID() string {
	if h.cursor >= len(h.results) {
		return ""
	}
	return h.results[h.cursor].entry.ID
}

func (h *historyState) questionRef() int64 {
	if h.cursor < 0 || h.cursor >= len(h.results) {
		return 0
	}
	row := h.results[h.cursor]
	if !slices.Contains(row.entry.Discussion, row.snippet) {
		return 0
	}
	const marker = " · #"
	i := strings.LastIndex(row.snippet, marker)
	if i < 0 {
		return 0
	}
	ref, _ := strconv.ParseInt(row.snippet[i+len(marker):], 10, 64)
	return ref
}

func (h *historyState) selectedLink() string {
	if h == nil || h.cursor >= len(h.results) {
		return ""
	}
	return h.results[h.cursor].link
}

func (h *historyState) filter(keepID string) {
	link := h.selectedLink()
	h.results = nil
	h.cursor = 0
	for _, entry := range h.entries {
		if h.prsOnly {
			for _, pr := range entry.Reviews {
				line := pr.SearchText()
				if strings.Contains(strings.ToLower(line+" "+entry.Title+" "+entry.Branch), strings.ToLower(h.search.Value())) {
					if entry.ID == keepID && pr.URL == link {
						h.cursor = len(h.results)
					}
					h.results = append(h.results, historyRow{entry: entry, snippet: line, link: pr.URL})
				}
			}
			continue
		}
		if line, ok := entry.MatchIn(store.SearchAreas[h.area], h.search.Value()); ok {
			if entry.ID == keepID {
				h.cursor = len(h.results)
			}
			h.results = append(h.results, historyRow{entry: entry, snippet: line})
		}
	}
}

func (m *Model) openHistory(query string, prs bool) {
	h := &historyState{returnFocus: m.focus, search: textinput.New(), prsOnly: prs}
	h.search.Prompt = "Find> "
	h.search.Width = max(1, m.width-8)
	h.search.Placeholder = "Search requests, people, files and decisions"
	if prs {
		h.search.Placeholder = "Search links, reported statuses, tasks and branches"
	}
	h.search.SetValue(query)
	h.search.Focus()
	m.history = h
	m.guide, m.focus, m.flash = nil, focusList, ""
	m.prompt.Blur()
	m.loadHistory()
}

// Leave the results in place while someone reads them. A fresh search
// uses the same local records, and Ctrl+R brings in newer activity.
func (m *Model) loadHistory() {
	m.reload()
	st, err := store.Open(m.repo)
	if err == nil {
		defer st.Close()
		m.history.entries, err = st.History(m.snap)
	}
	if err != nil {
		m.flash = err.Error()
		return
	}
	if !m.history.prsOnly {
		engine.AddHistoryFiles(m.repo, m.snap, m.history.entries)
		m.history.partial = slices.ContainsFunc(m.history.entries, func(e store.HistoryEntry) bool { return e.FilesIncomplete })
	}
	m.history.filter(m.history.selectedID())
}

func (h *historyState) heading(width int) string {
	area := store.SearchAreas[h.area]
	label := fmt.Sprintf("Project history · %s · Matches %d", area, len(h.results))
	if width < 48 {
		label = fmt.Sprintf("%s · Matches %d", area, len(h.results))
	}
	if h.partial && (area == store.FileSearch || area == store.Everywhere) {
		label += " · Some files unavailable"
	}
	return label
}

func (m Model) historyKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := m.history
	switch msg.String() {
	case "tab", "shift+tab":
		if h.prsOnly {
			return m, nil
		}
		dir := 1
		if msg.String() == "shift+tab" {
			dir = -1
		}
		h.area = (h.area + dir + len(store.SearchAreas)) % len(store.SearchAreas)
		h.search.Placeholder = "Search " + strings.ToLower(string(store.SearchAreas[h.area]))
		if store.SearchAreas[h.area] == store.DateSearch {
			h.search.Placeholder = "Last update in UTC · for example 2026-12"
		}
		h.filter(h.selectedID())
	case "esc":
		m.focus, m.history, m.flash = h.returnFocus, nil, ""
		if m.focus == focusPrompt {
			cmd := m.prompt.Focus()
			return m, cmd
		}
	case "up":
		h.cursor = max(0, h.cursor-1)
	case "down":
		h.cursor = min(max(0, len(h.results)-1), h.cursor+1)
	case "enter":
		m.openDetail()
	case "ctrl+r":
		m.loadHistory()
	case "ctrl+t":
		if ref := h.questionRef(); ref > 0 {
			m.openTranscript(h.selectedID(), ref)
		}
	case "ctrl+g":
		if h.prsOnly && h.selectedLink() != "" {
			cmd := m.fetchReview(h.selectedID(), h.selectedLink())
			return m, cmd
		}
	default:
		var cmd tea.Cmd
		before := h.search.Value()
		h.search, cmd = h.search.Update(msg)
		if h.search.Value() != before {
			h.filter("")
		}
		return m, cmd
	}
	return m, nil
}

func (h *historyState) view(width, limit int) string {
	if len(h.results) == 0 {
		if h.prsOnly {
			return trunc("No matching links · Open a task and press p to link a pull request.", width)
		}
		return mutedStyle.Render(trunc("No matching tasks · Try a shorter search", width))
	}
	rows := 1
	if limit >= 4 {
		rows = 2
	}
	n := limit / rows
	start := max(0, h.cursor-n+1)
	var lines []string
	for i := start; i < min(start+n, len(h.results)); i++ {
		e := h.results[i].entry
		date, _, _ := strings.Cut(e.UpdatedAt, "T")
		text := date + " · " + trunc(oneLine(outputText(e.Title)), max(12, width/2)) + " · " + oneLine(outputText(e.Branch+" · "+e.Progress))
		if i == h.cursor {
			lines = append(lines, selStyle.Render(fit("> "+text, width)))
		} else {
			lines = append(lines, trunc("  "+text, width))
		}
		if rows == 2 {
			sub := e.Assignee
			if e.Requester != "" {
				sub = e.Requester + " → " + sub
			}
			if h.results[i].snippet != "" {
				left := width - 7 - ansi.StringWidth(sub)
				if left < 16 || store.SearchAreas[h.area] == store.FileSearch {
					sub = excerpt(h.results[i].snippet, h.search.Value(), width-4)
				} else {
					sub += " · " + excerpt(h.results[i].snippet, h.search.Value(), left)
				}
			}
			if h.prsOnly {
				sub = h.results[i].snippet
			}
			lines = append(lines, mutedStyle.Render(trunc("    "+oneLine(outputText(sub)), width)))
		}
	}
	return strings.Join(lines, "\n")
}

// Keep the hit in view even for long paths and multiline decisions.
func excerpt(line, query string, width int) string {
	line = oneLine(outputText(line))
	lower := strings.ToLower(line)
	query = strings.ToLower(strings.TrimSpace(query))
	i := strings.Index(lower, query)
	if i <= 0 || ansi.StringWidth(lower[:i+len(query)]) <= width-1 {
		return line
	}
	start := utf8.RuneCountInString(lower[:i])
	runes := []rune(line)
	margin := max(0, (width-ansi.StringWidth(query)-2)/2)
	for start > 0 && margin > 0 {
		margin -= ansi.StringWidth(string(runes[start-1]))
		if margin < 0 {
			break
		}
		start--
	}
	return "…" + string(runes[start:])
}
