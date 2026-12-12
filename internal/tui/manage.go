package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

var priorities = []suggestion{
	{"high", "Use the next available slot after prerequisites"},
	{"normal", "Start in the usual order"},
	{"low", "Let other ready work go first"},
}

type managePage int

const (
	chooseTask managePage = iota
	chooseAction
	choosePriority
	chooseRole
	confirmCancel
)

// Keep the exact row and its version while choosing an action. Workers can
// change the queue at any time, including between the user's keystrokes.
type managerState struct {
	page               managePage
	direct, archived   bool
	pending, cancelled []store.Task
	task               store.Task
	row, option        int
	options            []suggestion
	message            string
}

func (s *managerState) rows() []store.Task {
	if s.archived {
		return s.cancelled
	}
	return s.pending
}

func (s *managerState) load(tasks []store.Task, id string) {
	s.pending, s.cancelled = nil, nil
	for _, task := range tasks {
		if !task.Manageable() {
			continue
		}
		if task.Status == "cancelled" {
			s.cancelled = append(s.cancelled, task)
		} else {
			s.pending = append(s.pending, task)
		}
	}
	slices.SortFunc(s.cancelled, func(a, b store.Task) int { return strings.Compare(b.UpdatedAt, a.UpdatedAt) })
	rank := func(t store.Task) int {
		switch t.Status {
		case "backlog":
			return 2
		case "paused":
			return 3
		}
		if len(t.WaitingOn()) > 0 {
			return 1
		}
		return 0
	}
	slices.SortFunc(s.pending, func(a, b store.Task) int {
		return cmp.Or(rank(a)-rank(b), store.CompareQueue(a.Parent, b.Parent))
	})
	s.row = max(0, min(s.row, len(s.rows())-1))
	for i, t := range s.rows() {
		if t.ID == id {
			s.row = i
			break
		}
	}
}

func (m *Model) openManager(direct bool) {
	s := &managerState{direct: direct}
	if direct {
		t := m.selected()
		if t == nil || !t.Manageable() {
			m.flash = "Choose a request that hasn't started · /manage to see them"
			return
		}
		s.actions(*t)
	} else {
		m.reload()
		s.load(m.snap.Tasks, "")
		if len(s.pending) == 0 && len(s.cancelled) > 0 {
			s.archived = true
		}
		m.prompt.Blur()
	}
	m.manager = s
	m.guide, m.flash = nil, ""
}

func (s *managerState) actions(t store.Task) {
	s.task = t
	s.page, s.option = chooseAction, 0
	s.options = nil
	if t.Status == "cancelled" {
		s.options = []suggestion{{"restore", "Return to Backlog without starting work"}}
		return
	}
	switch t.Status {
	case "paused":
		s.options = append(s.options, suggestion{"resume", "Queue this request with the latest project changes"})
	case "backlog":
		s.options = append(s.options, suggestion{"start", "Queue this request with the latest project changes"})
	}
	if t.Status != "paused" {
		s.options = append(s.options, suggestion{"pause", "Keep it out of the queue, even when its batch starts"})
	}
	s.options = append(s.options,
		suggestion{"priority", "Choose which request takes the next available slot"},
		suggestion{"assign", "Pick a role from the team saved with this request"},
		suggestion{"cancel", "Take it off the board and keep its history"},
	)
}

func (s *managerState) choose(page managePage, options []suggestion, current string) {
	s.page, s.options = page, options
	s.option = max(0, slices.IndexFunc(options, func(o suggestion) bool { return o.value == current }))
}

func (s *managerState) pick(action string) bool {
	switch action {
	case "cancel":
		s.page = confirmCancel
	case "priority":
		s.choose(choosePriority, priorities, s.task.Priority)
	case "assign":
		cfg, err := config.Parse(s.task.ConfigSnapshot)
		if err != nil {
			s.message = "Could not read the saved roles."
			return true
		}
		s.choose(chooseRole, roleChoices(cfg), cmp.Or(cfg.Assignment, "project"))
	default:
		return false
	}
	return true
}

func (m *Model) applyQueueChange(p store.Parent, change store.QueueChange) error {
	st, err := store.Open(m.repo)
	if err != nil {
		return err
	}
	defer st.Close()
	return engine.Manage(st, m.repo, p, change)
}

func (m Model) finishChange(change store.QueueChange) (tea.Model, tea.Cmd) {
	s := m.manager
	err := m.applyQueueChange(s.task.Parent, change)
	m.reload()
	message := map[string]string{
		"priority": "Priority changed to " + change.Value,
		"assign":   "Assistant choice saved",
		"cancel":   "Cancelled · /manage to restore",
		"restore":  "Restored to Backlog",
		"pause":    "Paused · z to resume",
		"resume":   "Resumed · queued",
		"start":    "Queued",
	}[change.Action]
	if err != nil {
		message = err.Error()
	}
	if s.direct {
		m.manager = nil
		m.flash = message
		if err == nil {
			m.rememberNotice(s.task.ID, change.Action)
		}
	} else {
		if err == nil {
			switch change.Action {
			case "pause":
				message = "Paused · Enter to manage or resume"
			case "restore":
				message = "Restored to Backlog · Tab to view"
			case "cancel":
				message = "Cancelled · Tab to view or restore"
			}
		}
		s.page = chooseTask
		s.message = message
		s.load(m.snap.Tasks, s.task.ID)
	}
	return m, nil
}

func moveChoice(i, n int, key string) int {
	switch key {
	case "up", "k":
		i--
	case "down", "j":
		i++
	case "home":
		i = 0
	case "end":
		i = n - 1
	case "pgup":
		i -= 5
	case "pgdown":
		i += 5
	}
	return max(0, min(n-1, i))
}

func (m Model) manageKey(key string) (tea.Model, tea.Cmd) {
	s := m.manager
	s.message = ""
	if key == "esc" || key == "q" {
		switch {
		case s.page == confirmCancel || s.page == chooseRole || s.page == choosePriority:
			s.actions(s.task)
		case s.page == chooseAction && !s.direct:
			s.page = chooseTask
			m.reload()
			s.load(m.snap.Tasks, s.task.ID)
		default:
			m.manager = nil
			if !s.direct && m.focus == focusPrompt {
				cmd := m.prompt.Focus()
				return m, cmd
			}
		}
		return m, nil
	}
	if s.page == chooseTask {
		rows := s.rows()
		switch key {
		case "tab", "shift+tab", "left", "right":
			s.archived = !s.archived
			s.row = 0
			m.reload()
			s.load(m.snap.Tasks, "")
		case "g":
			var id string
			if len(rows) > 0 {
				id = rows[s.row].ID
			}
			m.reload()
			s.load(m.snap.Tasks, id)
			s.message = "Refreshed"
		case "enter":
			if len(rows) > 0 {
				s.actions(rows[s.row])
			}
		default:
			s.row = moveChoice(s.row, len(rows), key)
		}
		return m, nil
	}
	if s.page == confirmCancel {
		if key == "c" {
			return m.finishChange(store.QueueChange{Action: "cancel"})
		}
		return m, nil
	}
	if key != "enter" {
		s.option = moveChoice(s.option, len(s.options), key)
		return m, nil
	}
	value := s.options[s.option].value
	switch s.page {
	case chooseAction:
		if !s.pick(value) {
			return m.finishChange(store.QueueChange{Action: value})
		}
	case chooseRole:
		return m.finishChange(store.QueueChange{Action: "assign", Value: value})
	case choosePriority:
		return m.finishChange(store.QueueChange{Action: "priority", Value: value})
	}
	return m, nil
}

func managerTitle(t store.Task) string {
	return fmt.Sprintf("%s · %s priority · %s · %s", t.Progress(), t.Priority, boardAssignee(&t), t.TargetBranch)
}

// A previous receipt must not contradict live status (for example, a
// "queued" banner above a card which already completed).
type queueNotice struct{ id, message, expected string }

func (m *Model) rememberNotice(id, action string) {
	status := map[string]string{"pause": "paused", "restore": "backlog", "cancel": "cancelled", "resume": "queued", "start": "queued", "save": "backlog", "merge": "merge_pending"}[action]
	m.notice = queueNotice{id, m.flash, status}
}

func (m *Model) clearNotice() {
	if m.notice.message != "" && m.flash == m.notice.message {
		m.flash = ""
	}
	m.notice = queueNotice{}
}

func (m *Model) refreshedQueue() {
	if s := m.manager; s != nil && s.page == chooseTask {
		var id string
		if rows := s.rows(); len(rows) > 0 {
			id = rows[s.row].ID
		}
		s.load(m.snap.Tasks, id)
	}
	if m.notice.id == "" || m.notice.expected == "" {
		return
	}
	if m.notice.expected == "merge_pending" {
		for _, t := range m.snap.Tasks {
			if t.ID == m.notice.id {
				m.refreshMergeNotice(t.Status, t.MergeRequested && !t.NeedsInput, taskName(t.Prompt))
				return
			}
			for _, sub := range t.Subtasks {
				if sub.ID == m.notice.id {
					m.refreshMergeNotice(sub.Status, sub.MergeRequested && !sub.NeedsInput, oneLine(outputText(sub.Key))+" · "+taskName(t.Prompt))
					return
				}
			}
		}
	}
	for _, t := range m.snap.Tasks {
		if t.ID == m.notice.id && t.Status == m.notice.expected {
			return
		}
	}
	m.clearNotice()
}

func (m *Model) refreshMergeNotice(status string, pending bool, title string) {
	if status == "complete" && m.flash == m.notice.message {
		m.flash = "Merged locally · " + title
		m.notice = queueNotice{message: m.flash}
	} else if status != "merge_pending" || !pending {
		m.clearNotice()
	}
}
