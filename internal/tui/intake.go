package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/engine"
)

type intakePage int

const (
	writeList intakePage = iota
	reviewList
	assignCard
	editCard
	editGoal
	confirmList
	listHelp
)

type batchOrder int

const (
	together batchOrder = iota
	inOrder
	overlaps
)

func (o batchOrder) label() string {
	return []string{"Start together", "Run in order", "Order possible overlaps"}[o]
}

type intakeCard struct {
	item engine.BatchItem
	omit bool
}

type batchEdit struct {
	cards  []intakeCard
	cursor int
}

type batchEditor struct {
	page                   intakePage
	order                  batchOrder
	input                  textarea.Model
	original               string
	asOne, parsedAsOne     bool
	settings               engine.Request
	mergeAsUsual           bool
	cards                  []intakeCard
	undo                   []batchEdit
	review, confirmation   engine.BatchPreview
	saving                 engine.Batch
	roles                  []suggestion
	titles                 map[string]string
	cursor, option, scroll int
	message                string
}

func (m *Model) openBatch(text string) {
	if text == "" {
		text = m.batchDraft
	}
	if config.NeedsSetup(m.repo) {
		m.batchDraft = text
		m.OpenSetup()
		if m.setup != nil {
			m.setup.message = "Choose your assistants first, then open /batch to continue."
		}
		return
	}
	m.loadAssignments()
	e := m.pausedBatch
	if e == nil || e.input.Value() != text {
		e = &batchEditor{settings: engine.Request{Priority: m.priority, Branch: m.branch, Mode: config.Vibes, After: slices.Clone(m.after), Check: m.check, Delivery: m.delivery}}
		e.write(writeList, text, m.width, m.height)
	} else {
		e.resize(m.width, m.height)
		e.input.Focus()
		e.message = "Draft resumed · Ctrl+S to review your cards"
	}
	e.roles = append([]suggestion{{"", "Suggest a role for each card"}}, m.assignments...)
	m.pausedBatch = nil
	m.intake = e
	m.prompt.Blur()
	m.guide, m.flash = nil, ""
}

func (e *batchEditor) write(page intakePage, value string, w, h int) {
	e.page, e.message = page, ""
	area := textarea.New()
	area.MaxHeight = 0
	area.ShowLineNumbers = false
	area.Prompt = "  "
	switch page {
	case writeList:
		area.Placeholder = "Add weekly emails\nShow the saved schedule on the settings screen"
	case editCard:
		area.Placeholder = "Describe one change"
	case editGoal:
		area.Placeholder = "For example, the saved choice survives a reload"
	}
	area.SetWidth(max(4, w))
	area.SetHeight(max(1, h-7))
	area.SetValue(value)
	area.Focus()
	e.input = area
}

func (e *batchEditor) typing() bool {
	return e.page == writeList || e.page == editCard || e.page == editGoal
}

func (e *batchEditor) resize(w, h int) {
	if e.typing() {
		e.input.SetWidth(max(4, w))
		e.input.SetHeight(max(1, h-7))
	}
}

func (e *batchEditor) count() int {
	count := 0
	for _, c := range e.cards {
		if !c.omit {
			count++
		}
	}
	return count
}

func (e *batchEditor) preview(repo string, reset bool) bool {
	b := engine.Batch{Common: e.settings, ProjectMerge: e.mergeAsUsual}
	for _, card := range e.cards {
		b.Items = append(b.Items, card.item)
	}
	p, err := engine.PreviewBatch(repo, b)
	if err != nil {
		e.message = err.Error()
		return false
	}
	e.review = p
	e.message = ""
	if reset {
		e.cursor = 0
		e.undo = nil
		for i, card := range p.Items {
			e.cards[i].omit = card.Duplicate > 0 || card.Existing != ""
		}
		if e.count() < len(e.cards) {
			e.message = "Repeats left out · Space to include"
		}
	}
	return true
}

func (m *Model) refreshBatchTitles() {
	m.reload()
	e := m.intake
	e.titles = map[string]string{}
	for _, t := range m.snap.Tasks {
		e.titles[t.ID] = taskName(t.Prompt)
	}
}

func (m *Model) readCards() {
	e := m.intake
	newText := strings.TrimSpace(e.input.Value())
	items := engine.SplitRequests(newText)
	if e.asOne && newText != "" {
		items = []engine.BatchItem{{Description: newText}}
	}
	if len(items) < 1 || len(items) > engine.MaxBatchSize {
		e.message = fmt.Sprintf("Enter 1–%d requests or keep the text on one card.", engine.MaxBatchSize)
		return
	}
	reset := newText != e.original || e.asOne != e.parsedAsOne || len(e.cards) == 0
	old := e.cards
	if reset {
		e.cards = make([]intakeCard, len(items))
		for i, item := range items {
			item.Assignee = m.assign
			e.cards[i].item = item
		}
	}
	if !e.preview(m.repo, reset) {
		e.cards = old
		return
	}
	e.original, e.parsedAsOne = newText, e.asOne
	m.refreshBatchTitles()
	e.input.Blur()
	e.page = reviewList
}

// After omissions, map the original positions to the displayed order.
// Dependencies never point at cards the user chose to leave out.
func (e *batchEditor) selectedBatch() engine.Batch {
	b := engine.Batch{Common: e.settings, Ordered: e.order == inOrder, ProjectMerge: e.mergeAsUsual}
	included := map[int]int{}
	for i, c := range e.cards {
		if c.omit {
			continue
		}
		item := c.item
		if e.order == overlaps {
			for _, n := range e.review.Items[i].Overlap {
				if previous := included[n]; previous > 0 {
					item.After = append(item.After, previous)
				}
			}
		}
		b.Items = append(b.Items, item)
		included[i+1] = len(b.Items)
	}
	return b
}

func (m *Model) confirmBatch() {
	e := m.intake
	if e.count() == 0 {
		e.message = "Choose at least one card with Space."
		return
	}
	e.saving = e.selectedBatch()
	p, err := engine.PreviewBatch(m.repo, e.saving)
	if err != nil {
		e.message = err.Error()
		return
	}
	e.confirmation = p
	m.refreshBatchTitles()
	e.page, e.scroll, e.message = confirmList, 0, ""
}

func (m *Model) commitBatch() {
	e := m.intake
	result, err := engine.SubmitBatch(m.repo, e.saving, e.confirmation.Fingerprint)
	if err != nil {
		e.preview(m.repo, false)
		e.message = err.Error()
		e.page = reviewList
		return
	}
	m.intake = nil
	m.batchDraft = ""
	m.prompt.SetValue("")
	m.priority = ""
	m.assign, m.delivery, m.check, m.after = "", "", "", nil
	m.openBatches(result.ID)
	m.batches.message = "Created " + counted(len(result.Tasks), "card") + " · Review each plan before work starts"
	if e.settings.Mode == config.Vibing {
		m.batches.message = "Queued " + counted(len(result.Tasks), "card")
	}
	if e.settings.Backlog {
		m.batches.message = "Saved " + counted(len(result.Tasks), "card") + " for later · s start remaining"
	}
}

func (m Model) intakeInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	e := m.intake
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "esc":
			if e.page == writeList {
				m.batchDraft = e.input.Value()
				e.input.Blur()
				m.pausedBatch = e
				m.flash = "Batch closed · /batch to resume this draft"
				m.intake = nil
				cmd := m.prompt.Focus()
				return m, cmd
			}
			e.input.Blur()
			e.page, e.message = reviewList, ""
			return m, nil
		case "tab":
			if e.page == writeList {
				e.asOne = !e.asOne
				return m, nil
			}
		case "ctrl+s", "ctrl+r":
			if e.page == writeList {
				m.readCards()
				return m, nil
			}
			text := strings.TrimSpace(e.input.Value())
			c := &e.cards[e.cursor]
			old := c.item
			before := slices.Clone(e.cards)
			if e.page == editGoal {
				c.item.Success = text
			} else {
				c.item.Description = text
			}
			if !e.preview(m.repo, false) {
				c.item = old
				return m, nil
			}
			if e.page == editCard && old.Description != text {
				c.omit = false
			}
			e.remember(before)
			e.page = reviewList
			e.input.Blur()
			return m, nil
		}
	}
	var cmd tea.Cmd
	e.input, cmd = e.input.Update(msg)
	return m, cmd
}
