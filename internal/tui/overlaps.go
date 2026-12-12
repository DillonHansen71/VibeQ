package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/engine"
	"vibeq/internal/store"
)

// Hold a snapshot while reading. Background ticks can change the queue
// but they must never replace one side of an open comparison.
type overlapBrowser struct {
	engine.OverlapReport
	cursor, edit int
	patch        *preview
	message      string
}

func (b *overlapBrowser) current() (engine.SharedFile, engine.PendingEdit) {
	if len(b.Files) == 0 {
		return engine.SharedFile{}, engine.PendingEdit{}
	}
	row := b.Files[b.cursor]
	return row, row.Edits[b.edit]
}

func (m *Model) openOverlaps() {
	var keep engine.SharedFile
	work := ""
	if m.overlaps != nil {
		row, edit := m.overlaps.current()
		keep, work = row, edit.WorkID()
	} else if m.inbox.queue != nil && m.inbox.cursor < len(m.inbox.queue) {
		work = m.inbox.queue[m.inbox.cursor].WorkID()
	}
	m.flash = ""
	m.reload()
	b := &overlapBrowser{OverlapReport: engine.SharedFiles(m.repo, m.snap, "")}
	m.overlaps = b
	if m.flash != "" {
		b.message = oneLine(outputText(m.flash))
	}
	for i, row := range b.Files {
		if keep.File != "" && (row.File != keep.File || row.Branch != keep.Branch || row.Project != keep.Project) {
			continue
		}
		if j := slices.IndexFunc(row.Edits, func(e engine.PendingEdit) bool { return e.WorkID() == work }); j >= 0 {
			b.cursor, b.edit = i, j
			return
		}
		if keep.File != "" {
			b.cursor = i
			return
		}
	}
}

func (m Model) overlapKey(key string) (tea.Model, tea.Cmd) {
	b := m.overlaps
	if b.patch != nil {
		if b.patch.closeOnKey(m.repo, key, m.height) {
			b.edit = b.patch.index
			b.patch = nil
		}
		return m, nil
	}
	row, edit := b.current()
	b.message = ""
	move := func(i int) {
		b.cursor = max(0, min(len(b.Files)-1, i))
		b.edit = 0
	}
	switch key {
	case "esc", "q", "o":
		m.overlaps = nil
	case "g":
		m.openOverlaps()
	case "home":
		move(0)
	case "end":
		move(len(b.Files) - 1)
	case "up", "k":
		move(b.cursor - 1)
	case "down", "j":
		move(b.cursor + 1)
	case "pgup":
		move(b.cursor - max(1, m.height/2))
	case "pgdown":
		move(b.cursor + max(1, m.height/2))
	case "tab", "right", "shift+tab", "left":
		if n := len(row.Edits); n > 0 {
			step := 1
			if key == "shift+tab" || key == "left" {
				step = -1
			}
			b.edit = (b.edit + step + n) % n
		}
	case "enter", "d":
		if edit.TaskID != "" {
			p := &preview{file: row.File, index: b.edit}
			for _, e := range row.Edits {
				p.changes = append(p.changes, store.Change{Label: e.Label(), Base: e.Base, Commit: e.Commit})
			}
			p.load(m.repo)
			b.patch = p
		}
	case "i":
		if edit.TaskID == "" {
			break
		}
		m.reload()
		queue := m.snap.DeliveryQueue()
		index := slices.IndexFunc(queue, func(r store.DeliveryItem) bool {
			return r.ParentID == edit.TaskID && r.SubtaskID == edit.PartID
		})
		if index < 0 {
			b.message = "This change isn’t in the merge queue now. Press g for the latest files."
			break
		}
		// Navigate only to the current queue row. A separate keypress is
		// needed to open the live review, even if it has changed meanwhile.
		if !m.inbox.open {
			m.focus, m.inbox.returnFocus, m.inbox.open = focusList, m.focus, true
			m.prompt.Blur()
		}
		m.overlaps = nil
		m.inbox.batch, m.inbox.subset = "", nil
		m.inbox.queue, m.inbox.cursor = queue, index
	}
	return m, nil
}

func (b *overlapBrowser) view(width, height int) string {
	w := max(1, width)
	row, edit := b.current()
	if b.patch != nil {
		top := []string{masthead("Compare · "+oneLine(outputText(row.File)), w, false, 0)}
		footer := []string{mutedStyle.Render(shortcuts(w, "Tab next edit", "Esc back", "↑↓ scroll"))}
		return panel(w, height, top, footer, func(limit int) []string {
			return strings.Split(b.patch.view(w, limit), "\n")
		})
	}
	title := fmt.Sprintf("Shared files · %d", len(b.Files))
	summary := counted(b.Compared, "pending change") + " compared"
	if w >= 76 {
		summary += " · Edits to the same file can still merge cleanly"
	}
	top := []string{masthead(title, w, false, 0), mutedStyle.Render(summary)}
	if b.Incomplete > 0 || b.Truncated {
		warning := fmt.Sprintf("Partial results · %d unavailable or incomplete changes", b.Incomplete)
		if b.Truncated {
			warning += " · file limit reached"
		}
		top = append(top, warnStyle.Render(warning))
	}
	hint := "g refresh · Esc back"
	if edit.TaskID != "" {
		hint = shortcuts(w, "Enter compare", "Tab edit", "Esc back", "i queue", "g refresh", "↑↓ file")
	}
	footer := []string{mutedStyle.Render(hint)}
	if b.message != "" {
		footer = append([]string{warnStyle.Render(b.message)}, footer...)
	}
	return panel(w, height, top, footer, func(limit int) []string {
		if len(b.Files) == 0 {
			return []string{"No shared files found in the available changes.", mutedStyle.Render("VibeQ compares saved edits for the same destination. Press g after work finishes.")}
		}
		details := 0
		if limit >= 4 {
			details = min(limit-1, min(1+len(row.Edits)*2, max(3, limit/2, limit-len(b.Files))))
		}
		page := limit - details
		start := max(0, min(b.cursor-page/2, len(b.Files)-page))
		var lines []string
		for i := start; i < min(start+page, len(b.Files)); i++ {
			r := b.Files[i]
			label := fmt.Sprintf("%d edits · %s", len(r.Edits), oneLine(outputText(r.File)))
			if i == b.cursor {
				lines = append(lines, selStyle.Render(fit("> "+label, w)))
			} else {
				lines = append(lines, "  "+label)
			}
		}
		if details == 0 {
			return lines
		}
		dest := "Local"
		if row.Project != "" {
			dest = "GitHub · " + row.Project
		}
		where := fmt.Sprintf("%d of %d · %s → %s", b.cursor+1, len(b.Files), dest, row.Branch)
		lines = append(lines, pendStyle.Render(oneLine(outputText(where))))
		rows := 1
		if details >= 5 {
			rows = 2
		}
		n := (details - 1) / rows
		first := max(0, min(b.edit-n/2, len(row.Edits)-n))
		for i := first; i < min(first+n, len(row.Edits)); i++ {
			e := row.Edits[i]
			line := fmt.Sprintf("%d  %s", i+1, oneLine(outputText(e.Label())))
			if i == b.edit {
				lines = append(lines, titleStyle.Render("› "+line))
			} else {
				lines = append(lines, "  "+line)
			}
			if rows > 1 {
				meta := assistantName(e.Assistant) + " · " + e.TaskID
				if e.ReviewURL != "" {
					meta += " · " + e.ReviewURL
				}
				lines = append(lines, mutedStyle.Render("     "+oneLine(outputText(meta))))
			}
		}
		return lines
	})
}
