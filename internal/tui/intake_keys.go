package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
)

func (e *batchEditor) remember(cards []intakeCard) {
	if len(e.undo) == 32 {
		e.undo = slices.Delete(e.undo, 0, 1)
	}
	e.undo = append(e.undo, batchEdit{cards, e.cursor})
}

func (e *batchEditor) undoEdit(repo string) {
	if len(e.undo) == 0 {
		e.message = "No card edits to undo."
		return
	}
	prev := e.undo[len(e.undo)-1]
	old := e.cards
	e.cards = prev.cards
	if !e.preview(repo, false) {
		e.cards = old
		return
	}
	e.undo = slices.Delete(e.undo, len(e.undo)-1, len(e.undo))
	e.cursor = prev.cursor
	e.message = "Undid last card edit."
}

// Combining preserves both requests and both goals, using the first role.
func (e *batchEditor) combine(repo string) {
	i := e.cursor
	earlier := i - 1
	for earlier >= 0 && e.cards[earlier].omit {
		earlier--
	}
	if earlier < 0 {
		e.message = "Choose a card below one you want to combine it with."
		return
	}
	old := slices.Clone(e.cards)
	prev, card := &e.cards[earlier].item, e.cards[i].item
	prev.Description += "\n" + card.Description
	prev.Success = strings.TrimSpace(prev.Success + "\n" + card.Success)
	prev.AfterTasks = slices.Concat(prev.AfterTasks, card.AfterTasks)
	slices.Sort(prev.AfterTasks)
	prev.AfterTasks = slices.Compact(prev.AfterTasks)
	e.cards = slices.Delete(e.cards, i, i+1)
	if !e.preview(repo, false) {
		e.cards = old
		return
	}
	e.remember(old)
	e.cursor = earlier
	e.message = fmt.Sprintf("Combined on card %d · Check its role and goal · u undo", earlier+1)
}

func (e *batchEditor) assign(repo string, all bool) {
	old := slices.Clone(e.cards)
	for i := range e.cards {
		if !all && i != e.cursor {
			continue
		}
		e.cards[i].item.Assignee = e.roles[e.option].value
	}
	if !e.preview(repo, false) {
		e.cards = old
		return
	}
	e.remember(old)
	e.page = reviewList
}

func (m Model) intakeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	e := m.intake
	key := msg.String()
	if e.typing() {
		return m.intakeInput(msg)
	}
	e.message = ""
	switch e.page {
	case confirmList, listHelp:
		switch key {
		case "q", "esc", "?":
			e.page = reviewList
		case "enter":
			if e.page == confirmList {
				m.commitBatch()
			} else {
				e.page = reviewList
			}
		case "j", "down":
			e.scroll++
		case "k", "up":
			e.scroll = max(0, e.scroll-1)
		case "pgdown":
			e.scroll += max(1, m.height-8)
		case "pgup":
			e.scroll = max(0, e.scroll-max(1, m.height-8))
		case "home":
			e.scroll = 0
		case "end":
			e.scroll = 1 << 30
		}
		return m, nil
	case assignCard:
		switch key {
		case "q", "esc", "a":
			e.page = reviewList
		case "up", "k", "shift+tab":
			e.option = max(0, e.option-1)
		case "down", "j", "tab":
			e.option = min(len(e.roles)-1, e.option+1)
		case "enter", "A":
			e.assign(m.repo, key == "A")
		}
		return m, nil
	}
	switch key {
	case "esc", "q":
		e.write(writeList, e.original, m.width, m.height)
		e.message = "Editing the source list resets individual card edits."
	case "up", "k":
		e.cursor = max(0, e.cursor-1)
	case "down", "j":
		e.cursor = min(len(e.cards)-1, e.cursor+1)
	case "home":
		e.cursor = 0
	case "end":
		e.cursor = len(e.cards) - 1
	case "pgdown":
		e.cursor = min(len(e.cards)-1, e.cursor+max(1, m.height-12))
	case "pgup":
		e.cursor = max(0, e.cursor-max(1, m.height-12))
	case " ", "space":
		e.remember(slices.Clone(e.cards))
		e.cards[e.cursor].omit = !e.cards[e.cursor].omit
	case "u":
		e.undoEdit(m.repo)
	case "J", "K", "ctrl+up", "ctrl+down":
		next := e.cursor + 1
		if key == "K" || key == "ctrl+up" {
			next = e.cursor - 1
		}
		if next >= 0 && next < len(e.cards) {
			before := slices.Clone(e.cards)
			e.cards[e.cursor], e.cards[next] = e.cards[next], e.cards[e.cursor]
			if !e.preview(m.repo, false) {
				e.cards[e.cursor], e.cards[next] = e.cards[next], e.cards[e.cursor]
			} else {
				e.remember(before)
				e.cursor = next
			}
		}
	case "a":
		e.page = assignCard
		e.option = max(0, slices.IndexFunc(e.roles, func(r suggestion) bool { return r.value == e.cards[e.cursor].item.Assignee }))
	case "e":
		e.write(editCard, e.cards[e.cursor].item.Description, m.width, m.height)
	case "g":
		e.write(editGoal, e.cards[e.cursor].item.Success, m.width, m.height)
	case "x":
		e.combine(m.repo)
	case "w", "ctrl+o":
		m.refreshBatchTitles()
		m.pickOrder(false)
	case "o", "tab":
		e.order = (e.order + 1) % 3
	case "shift+tab":
		e.order = (e.order + 2) % 3
	case "m":
		if e.settings.Mode == config.Vibes {
			e.settings.Mode = config.Vibing
		} else {
			e.settings.Mode = config.Vibes
		}
	case "p":
		if e.settings.Delivery != "" && e.settings.Delivery != "local" {
			e.message = "GitHub publishing always needs approval."
			break
		}
		e.mergeAsUsual = !e.mergeAsUsual
		if !e.preview(m.repo, false) {
			e.mergeAsUsual = !e.mergeAsUsual
			break
		}
		if e.mergeAsUsual {
			e.message = "Using project delivery settings · " + e.review.Merge
		} else {
			e.message = "Manual local approval for every change"
		}
	case "s":
		e.settings.Backlog = !e.settings.Backlog
	case "?":
		e.page, e.scroll = listHelp, 0
	case "ctrl+s":
		e.settings.Backlog = true
		m.confirmBatch()
	case "enter":
		m.confirmBatch()
	}
	return m, nil
}
