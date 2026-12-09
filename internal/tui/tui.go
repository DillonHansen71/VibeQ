// Package tui is the vibeQ terminal interface.
// It reads and writes the shared SQLite store. A separate worker process
// performs git operations and harness commands.
package tui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
	"vibeq/internal/update"
)

const (
	focusPrompt = iota
	focusList
)

type tickMsg struct{}
type updateNoticeMsg string

type Model struct {
	queue                    config.QueueSettings
	frame                    int
	motion                   bool
	setup                    *setupEditor
	editPhase                *phaseEditor
	showTokens               bool
	tokenOffset              int
	repo                     string
	branch                   string
	branches                 []string
	activity                 bool
	outputID, output         string
	outputFull, outputFrozen bool
	outputBack               int
	planChoice               string
	summaryKey               string
	changeSummary            string
	updateNotice             string
	childID                  string
	check                    string
	mode                     string
	revision                 textinput.Model
	revisionID               string
	replyTo                  store.InputRequest
	pastDiscussions          []store.InputRequest
	focus                    int
	slashChoice              string
	prompt                   textinput.Model
	snap                     store.Snapshot
	order                    []string
	cursor                   int
	detail                   bool
	scroll                   int
	help                     bool
	flash                    string
	width                    int
	height                   int
}

func New(repo string) Model {
	ti := textinput.New()
	ti.Placeholder = "Describe a change to land on this branch"
	ti.Prompt = "> "
	ti.CharLimit = 4000
	ti.Width = 72
	ti.Focus()
	m := Model{motion: os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == "", repo: repo, prompt: ti, width: 80, height: 24, focus: focusPrompt, branch: "main", mode: config.Vibing}
	if b, err := gitx.CurrentBranch(repo); err == nil {
		m.branch = b
	} else if branches, err := gitx.Branches(repo); err == nil && len(branches) > 0 {
		m.branch = branches[0]
	}
	m.reload()
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.schedule(), func() tea.Msg {
		return updateNoticeMsg(update.StartupNotice())
	})
}

func (m Model) schedule() tea.Cmd {
	return tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case catalogMsg:
		if s := m.setup; s != nil && s == msg.editor {
			selected := ""
			active := s.draft.Assistant == msg.harness && (s.page == modelPage || s.page == effortPage)
			if active {
				selected = s.options()[s.cursor]
			}
			delete(s.loading, msg.harness)
			s.catalogs[msg.harness] = msg.catalog
			if active {
				s.selectPage(s.page, selected)
			}
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.editPhase != nil {
			m.editPhase.resize(msg.Width, msg.Height)
		}
		m.width = max(m.width, 1)
		m.prompt.Width = max(1, m.width-4)
		m.revision.Width = max(1, m.width-12)
		return m, nil
	case updateNoticeMsg:
		m.updateNotice = string(msg)
		return m, nil
	case tickMsg:
		m.reload()
		m.advanceMeter()
		return m, m.schedule()
	case tea.KeyMsg:
		return m.onKey(msg)
	}
	if m.editPhase != nil {
		return m.editPrompt(msg)
	}
	if m.setup != nil {
		if m.setup.textPage() {
			var cmd tea.Cmd
			m.setup.custom, cmd = m.setup.custom.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	if m.revisionID != "" {
		var cmd tea.Cmd
		m.revision, cmd = m.revision.Update(msg)
		return m, cmd
	}
	if m.focus == focusPrompt && !m.detail {
		var cmd tea.Cmd
		m.prompt, cmd = m.prompt.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) onKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if m.editPhase != nil {
		return m.editPrompt(msg)
	}
	if m.showTokens {
		switch msg.String() {
		case "esc", "q":
			m.showTokens = false
		case "up", "k":
			m.tokenOffset = max(0, m.tokenOffset-1)
		case "down", "j":
			rows, _ := projectUsage(m.snap.Tasks)
			m.tokenOffset = min(max(0, len(rows)-max(1, m.height-2)), m.tokenOffset+1)
		}
		return m, nil
	}
	if m.setup != nil {
		return m.setupKey(msg)
	}
	if m.detail {
		return m.onDetailKey(msg)
	}
	if m.focus == focusPrompt {
		if menu := m.slashMenu(); menu != nil && m.handleSuggestion(menu, msg) {
			return m, nil
		}
		m.slashChoice = ""
		switch msg.String() {
		case "enter":
			return m.submit()
		case "tab", "esc":
			m.focus = focusList
			m.help = false
			m.prompt.Blur()
			return m, nil
		case "ctrl+b":
			m.cycleBranch(1)
			return m, nil
		default:
			var cmd tea.Cmd
			m.prompt, cmd = m.prompt.Update(msg)
			return m, cmd
		}
	}
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "tab":
		m.focus = focusPrompt
		m.prompt.Focus()
		return m, textinput.Blink
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "enter":
		m.openDetail()
	case "m":
		m.requestMerge()
	case "r":
		m.retry()
	case "g":
		m.reload()
	case "ctrl+b":
		m.cycleBranch(1)
	}
	return m, nil
}

func (m *Model) openDetail() {
	task := m.selected()
	if task == nil {
		return
	}
	m.detail = true
	m.flash = ""
	m.planChoice = ""
	m.activity = false
	m.outputFull = false
	m.outputFrozen = false
	m.outputBack = 0
	m.refreshOutput()
	m.refreshSummary()
	m.scroll = 0
	m.childID = ""
	m.cycleReadyChild(1)
}

func readyToMerge(sub store.Subtask) bool {
	return sub.Status == "merge_pending" && !sub.NeedsInput && !sub.Held && !sub.MergeRequested
}

func (m *Model) cycleReadyChild(dir int) {
	task := m.selected()
	if task == nil {
		return
	}
	var ready []string
	for _, sub := range task.Subtasks {
		if readyToMerge(sub) {
			ready = append(ready, sub.ID)
		}
	}
	if len(ready) == 0 {
		m.childID = ""
		return
	}
	index := slices.Index(ready, m.childID)
	if index < 0 && dir < 0 {
		index = 0
	}
	m.childID = ready[(index+dir+len(ready))%len(ready)]
}

func (m Model) onDetailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.outputFull {
		switch msg.String() {
		case "esc", "q", "o":
			m.outputFull, m.outputFrozen = false, false
			m.outputBack = 0
			m.refreshOutput()
		case "k", "up", "pgup":
			step := 1
			if msg.String() == "pgup" {
				step = max(1, m.height-7)
			}
			m.outputFrozen = true
			visible := max(1, m.height-5)
			if m.flash != "" {
				visible--
			}
			if m.updateNotice != "" {
				visible--
			}
			m.outputBack = min(max(0, len(m.outputLines(m.width))-max(1, visible)), m.outputBack+step)
		case "j", "down", "pgdown":
			step := 1
			if msg.String() == "pgdown" {
				step = max(1, m.height-7)
			}
			m.outputBack = max(0, m.outputBack-step)
			if m.outputBack == 0 {
				m.outputFrozen = false
				m.refreshOutput()
			}
		case "end", " ":
			m.outputBack = 0
			m.outputFrozen = false
			m.refreshOutput()
		}
		return m, nil
	}
	if m.revisionID != "" {
		switch msg.String() {
		case "esc":
			m.revisionID = ""
		case "enter":
			if feedback := strings.TrimSpace(m.revision.Value()); feedback != "" {
				if strings.HasPrefix(m.revisionID, "follow:") {
					task := m.selected()
					if task == nil || m.revisionID != "follow:"+task.ID {
						m.revisionID = ""
						m.flash = "Task selection changed"
						return m, nil
					}
					id, err := engine.Submit(m.repo, task.TargetBranch, feedback+"\nFollow-up to "+task.ID+": "+taskName(task.Prompt), "", task.Mode)
					if err != nil {
						m.flash = err.Error()
						return m, nil
					}
					m.revisionID = ""
					m.flash = "Queued follow-up " + id
					m.reload()
				} else {
					if strings.HasPrefix(m.revisionID, "chat:") {
						m.saveDiscussion(m.replyTo, feedback)
					} else {
						m.respondPlan(m.revisionID, feedback)
					}
				}
			}
		default:
			var cmd tea.Cmd
			m.revision, cmd = m.revision.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	switch msg.String() {
	case "esc", "q":
		m.detail = false
		return m, nil
	case "o":
		m.outputFull = true
		m.refreshOutput()
	case "l":
		m.activity = !m.activity
		m.reload()
		m.scroll = 0
	case "f":
		if task := m.selected(); task != nil {
			m.revisionID = "follow:" + task.ID
			m.revision = textinput.New()
			m.revision.Prompt = "Follow-up> "
			m.revision.Placeholder = "Describe the next change"
			m.revision.Width = max(1, m.width-12)
			return m, m.revision.Focus()
		}
	case "enter", "c":
		if in, ok := m.question(); ok {
			cmd := m.composeReply(in)
			return m, cmd
		}
	case "a", "e":
		if in, ok := m.question(); ok {
			last := in.LastTurn()
			if msg.String() == "a" && last.Role == "assistant" && last.Proposal != "" {
				m.saveDiscussion(in, "")
			} else if msg.String() == "e" && (in.Phase == "plan" || in.BlockedTransition == "rework_plan") && last.Role != "user" {
				m.revisionID = in.ID
				m.revision = textinput.New()
				m.revision.Prompt = "Revision> "
				m.revision.Placeholder = "Describe the changes you want"
				m.revision.Width = max(1, m.width-12)
				return m, m.revision.Focus()
			} else if msg.String() == "a" && (last.Role == "" || last.Role == "notice") && (in.Phase == "plan" || in.BlockedTransition == "rework_plan") {
				m.respondPlan(in.ID, "")
			}
		}
	case "tab", "shift+tab":
		dir := 1
		if msg.String() == "shift+tab" {
			dir = -1
		}
		if qs := m.openQuestions(); len(qs) > 1 {
			current, _ := m.question()
			i := slices.IndexFunc(qs, func(in store.InputRequest) bool { return in.ID == current.ID })
			m.planChoice = qs[(i+dir+len(qs))%len(qs)].ID
			m.scroll = 0
		} else {
			m.cycleReadyChild(dir)
		}
	case "j", "down":
		m.scroll++
	case "k", "up":
		if m.scroll > 0 {
			m.scroll--
		}
	case "m":
		m.requestMerge()
	case "r":
		if in, ok := m.question(); ok && in.LastTurn().Role == "notice" && in.Phase != "plan" && in.BlockedTransition != "rework_plan" {
			m.retryQuestion(in)
		}
	}
	return m, nil
}

func (m *Model) respondPlan(request, feedback string) {
	task := m.selected()
	in, ok := m.question()
	if task == nil || !ok || in.ID != request {
		m.flash = "Plan changed. Reopen the current proposal."
		m.revisionID = ""
		return
	}
	st, err := store.Open(m.repo)
	if err == nil {
		defer st.Close()
		err = st.RespondPlan(task.ID, request, feedback)
	}
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.revisionID = ""
	m.flash = "Plan approved"
	if feedback != "" {
		m.flash = "Revision requested"
	}
	m.scroll = 0
	m.reload()
}

func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.prompt.Value())
	if text == "" {
		return m, nil
	}
	if strings.HasPrefix(text, "/") {
		m.applySlash(text)
		m.prompt.SetValue("")
		return m, nil
	}
	if config.NeedsSetup(m.repo) {
		m.OpenSetup()
		if m.setup != nil {
			m.setup.message = "Save your assistant settings, then submit your task."
		}
		return m, nil
	}
	id, err := engine.Submit(m.repo, m.branch, text, m.check, m.mode)
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
	m.prompt.SetValue("")
	m.check = ""
	m.flash = "queued " + id
	m.reload()
	return m, nil
}

func (m *Model) applySlash(text string) {
	fields := strings.SplitN(strings.TrimSpace(text), " ", 2)
	arg := ""
	if len(fields) == 2 {
		arg = strings.TrimSpace(fields[1])
	}
	switch fields[0] {
	case "/parallel":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 {
			m.flash = "Choose a positive number of tasks"
			return
		}
		if err := config.SaveParallel(m.repo, n); err != nil {
			m.flash = err.Error()
			return
		}
		m.queue.ParallelTasks = n
		m.flash = fmt.Sprintf("Parallel task limit set to %d · merges run one at a time", n)
	case "/merge":
		if arg != "auto" && arg != "manual" {
			m.flash = "Choose auto or manual merge approval"
			return
		}
		auto := arg == "auto"
		if err := config.SaveAutoMerge(m.repo, auto); err != nil {
			m.flash = err.Error()
			return
		}
		m.queue.AutoMerge = auto
		m.flash = "Merge approval for new Vibes and Vibing tasks: " + arg
	case "/motion":
		m.motion = !m.motion
		m.frame = 0
		m.flash = "Activity animation off"
		if m.motion {
			m.flash = "Activity animation on"
		}
	case "/prompts":
		for _, phase := range promptPhases {
			if phase.value == arg {
				m.openPhase(arg)
				return
			}
		}
		m.prompt.SetValue("/prompts ")
	case "/tokens":
		m.showTokens = true
		m.tokenOffset = 0
	case "/setup":
		m.OpenSetup()
	case "/help", "/h":
		m.help = !m.help
	case "/mode":
		mode, err := config.ParseMode(arg)
		if err != nil {
			m.flash = err.Error()
			return
		}
		m.mode = mode
		m.flash = "Submission mode: " + config.ModeLabel(mode)
	case "/branch":
		if arg == "" {
			m.flash = "usage: /branch name"
			return
		}
		if err := gitx.BranchExists(m.repo, arg); err != nil {
			m.flash = err.Error()
			return
		}
		m.branch = arg
		m.flash = "target branch " + arg
		m.reload()
	case "/check":
		m.check = arg
		if arg == "" {
			m.flash = "acceptance check cleared"
			return
		}
		m.flash = "acceptance check set"
	case "/quit", "/q":
		m.help = false
	default:
		m.flash = "unknown command " + fields[0]
	}
}

func (m *Model) requestMerge() {
	task := m.selected()
	if task == nil {
		m.flash = "no task selected"
		return
	}
	id, label := task.ID, task.ID
	if len(task.Subtasks) > 0 {
		if !m.detail {
			m.openDetail()
			return
		}
		sub := m.selectedChild(task)
		if sub == nil || !readyToMerge(*sub) {
			m.flash = "Select a ready subtask with tab"
			return
		}
		id, label = sub.ID, sub.Key
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	if err := st.RequestMerge(id); err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "merge requested for " + label
	m.reload()
}

func (m Model) selectedChild(task *store.Task) *store.Subtask {
	for i := range task.Subtasks {
		if task.Subtasks[i].ID == m.childID {
			return &task.Subtasks[i]
		}
	}
	return nil
}

func (m *Model) retry() {
	task := m.selected()
	if task == nil {
		m.flash = "no task selected"
		return
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	if err := st.ResolveRetry(task.ID); err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "retrying " + task.ID
	m.reload()
}

func (m *Model) cycleBranch(dir int) {
	if len(m.branches) == 0 {
		return
	}
	i := slices.Index(m.branches, m.branch)
	if i < 0 {
		i = 0
	}
	i = (i + dir) % len(m.branches)
	if i < 0 {
		i += len(m.branches)
	}
	m.branch = m.branches[i]
	m.flash = "target branch " + m.branch
	m.reload()
}

func (m *Model) move(d int) {
	if len(m.order) == 0 {
		return
	}
	m.cursor += d
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.order) {
		m.cursor = len(m.order) - 1
	}
}

func (m *Model) reload() {
	if settings, err := config.ReadQueue(m.repo); err == nil {
		m.queue = settings
	}
	prev := ""
	if m.cursor >= 0 && m.cursor < len(m.order) {
		prev = m.order[m.cursor]
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	snap, err := st.Snapshot()
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.snap = snap
	if branches, err := gitx.Branches(m.repo); err == nil {
		m.branches = branches
	}
	m.order = orderIDs(m.branch, snap.Tasks)
	m.cursor = 0
	for i, id := range m.order {
		if id == prev {
			m.cursor = i
			break
		}
	}
	if t := m.selected(); t != nil && m.detail && m.activity {
		m.pastDiscussions, err = st.PastDiscussions(t.ID)
		if err != nil {
			m.flash = err.Error()
		}
	}
	m.refreshSummary()
	m.refreshOutput()
}

func (m Model) selected() *store.Task {
	if m.cursor < 0 || m.cursor >= len(m.order) {
		return nil
	}
	id := m.order[m.cursor]
	for i := range m.snap.Tasks {
		if m.snap.Tasks[i].ID == id {
			return &m.snap.Tasks[i]
		}
	}
	return nil
}

func (m Model) taskByID(id string) (store.Task, bool) {
	for _, task := range m.snap.Tasks {
		if task.ID == id {
			return task, true
		}
	}
	return store.Task{}, false
}

func (m Model) View() string {
	if m.editPhase != nil {
		return m.editPhase.view(m.width)
	}
	if m.showTokens {
		return m.tokenView()
	}
	if m.setup != nil {
		return m.setup.view(m.width, m.height)
	}
	width := m.width
	header := m.header(width)
	if !m.detail && !m.help && m.slashMenu() == nil && m.height >= 8 {
		header += "\n" + mutedStyle.Render(m.tokenLine(width))
	}
	if m.updateNotice != "" {
		header += "\n" + titleStyle.Render(trunc(m.updateNotice, width))
	}
	if m.flash != "" {
		header += "\n" + warnStyle.Render(trunc(oneLine(m.flash), width))
	}
	entry := m.prompt.View()
	if m.focus == focusList && !m.detail && !m.help {
		if in, ok := m.question(); ok {
			ask := plainQuestion(in)
			if last := in.LastTurn(); last.Role == "assistant" {
				ask = last.Message
			}
			entry = warnStyle.Render(trunc("Your input · "+oneLine(outputText(ask)), width))
		}
	}
	if m.detail {
		entry = ""
	}
	if m.revisionID != "" {
		entry = m.revision.View()
	}
	footer := []string{
		ruleStyle.Render(strings.Repeat("─", width)),
		entry,
		mutedStyle.Render(trunc(m.footer(), width)),
	}
	// Reserve a visible task row even when a resize leaves little room for chrome.
	headLines := strings.Split(header, "\n")
	footCount := min(len(footer), max(0, m.height-2))
	footer = footer[len(footer)-footCount:]
	headLines = headLines[:min(len(headLines), max(0, m.height-footCount-1))]
	limit := max(1, m.height-len(headLines)-len(footer))
	var menuLines []string
	if menu := m.slashMenu(); menu != nil {
		menuLines = menu.lines(width, min(limit, 6))
		limit -= len(menuLines)
		if len(footer) > 0 {
			footer[len(footer)-1] = mutedStyle.Render(trunc("↑↓ select · Tab complete · Enter choose · Esc cancel", width))
		}
	}
	var body string
	switch {
	case limit == 0:
	case m.help:
		lines := strings.Split(strings.TrimSuffix(m.helpView(width), "\n"), "\n")
		body = strings.Join(lines[:min(limit, len(lines))], "\n")
	case m.detail && m.outputFull:
		body = m.outputView(width, limit)
	case m.detail:
		body = m.detailView(width, limit)
	default:
		body = m.listView(width, limit)
	}
	if body != "" {
		headLines = append(headLines, body)
	}
	headLines = append(headLines, menuLines...)
	return strings.Join(append(headLines, footer...), "\n")
}

func (m Model) header(width int) string {
	name := m.repo
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	branch, mode := m.branch, m.mode
	if task := m.selected(); m.detail && task != nil {
		branch, mode = task.TargetBranch, task.Mode
	}
	context := name + " · " + branch + " · " + config.ModeLabel(mode)
	browsing := !m.detail && !m.help && m.slashMenu() == nil
	expanded := width >= 58 && m.height >= 18 && browsing
	frame := 0
	if browsing {
		frame = m.frame
	}
	return masthead(context, width, expanded, frame)
}

func (m Model) listView(width, limit int) string {
	if len(m.snap.Tasks) == 0 {
		return mutedStyle.Render(trunc("No tasks yet. Use /setup to choose assistants, or enter a task.", width))
	}
	var lines []string
	selectedLine := 0
	index := 0
	for _, branch := range branchOrder(m.branch, m.snap.Tasks) {
		groups := groupBranch(branch, m.snap.Tasks)
		if len(groups) == 0 {
			continue
		}
		lines = append(lines, titleStyle.Render(trunc(branch, width)))
		for _, g := range groups {
			for _, task := range g.tasks {
				key := groupKey(task)
				mark := taskMark(key)
				name := trunc(taskName(task.Prompt), width/2)
				line := "    " + colorStatus(key).Render(mark) + " " + name
				meta := statusLabel(key)
				if d := age(task); d != "" {
					meta += "  " + d
				}
				if full, ok := m.taskByID(task.ID); ok {
					if tok := tokensOf(full); tok > 0 {
						meta += fmt.Sprintf("  %d tok", tok)
					}
				}
				gap := width - lipgloss.Width(line) - lipgloss.Width(meta) - 2
				if gap < 1 {
					gap = 1
				}
				row := line + strings.Repeat(" ", gap) + mutedStyle.Render(meta)
				if index == m.cursor {
					selectedLine = len(lines)
					if m.focus == focusList {
						row = selStyle.Render(fit("> "+mark+" "+name+"  "+meta, width))
					}
				}
				lines = append(lines, trunc(row, width))
				if task.NeedsInput {
					for _, in := range inputsFor(m.snap, task.ID) {
						lines = append(lines, badStyle.Render(trunc("      "+oneLine(in.Summary), width)))
					}
				}
				index++
			}
		}
	}
	start := max(0, selectedLine-limit+1)
	return strings.Join(lines[start:min(start+limit, len(lines))], "\n")
}

func (m Model) detailView(width, limit int) string {
	full := m.selected()
	if full == nil {
		return mutedStyle.Render("No task selected.")
	}
	var lines []string
	lines = append(lines, titleStyle.Render(taskName(full.Prompt)), colorStatus(groupKey(full.Parent)).Render(statusLabel(groupKey(full.Parent))+" · "+full.TargetBranch), "")
	question, open := m.question()
	if open {
		lines = append(lines, m.questionLines(question, width)...)
		lines = append(lines, "")
	}
	lines = append(lines, strings.Split(lipgloss.NewStyle().Width(width).Render(m.changeSummary), "\n")...)
	lines = append(lines, "")
	for _, in := range inputsFor(m.snap, full.ID) {
		if action := in.WorkerActivity(); action != "" {
			lines = append(lines, action)
		}
		if m.activity && in.ID == question.ID {
			lines = append(lines, "Technical details")
			lines = append(lines, strings.Split(lipgloss.NewStyle().Width(width).Render(in.Summary+"\n"+in.Evidence), "\n")...)
		}
	}
	if !open && !m.activity && (m.output != "" || full.Status == "running" || full.Status == "queued") {
		label := "Task output"
		if activeTask(*full) {
			label = "Live output"
		}
		lines = append(lines, titleStyle.Render(label)+"  "+mutedStyle.Render("o expand"))
		recent := m.outputLines(width)
		count := min(5, max(1, limit-len(lines)))
		lines = append(lines, recent[max(0, len(recent)-count):]...)
		lines = append(lines, "")
	}
	if m.activity {
		for _, past := range m.pastDiscussions {
			lines = append(lines, titleStyle.Render("Previous discussion · "+past.Phase))
			for _, turn := range past.Discussion {
				lines = append(lines, turnLines(turn, width)...)
			}
			lines = append(lines, "")
		}
		lines = append(lines, "Task "+full.ID+" · base "+shortHash(full.BaseCommit))
		if full.CandidateCommit != "" {
			lines = append(lines, "candidate  "+shortHash(full.CandidateCommit))
		}
		if full.LandingCommit != "" {
			lines = append(lines, okStyle.Render("landed     "+shortHash(full.LandingCommit)))
		}
		lines = append(lines, "")
		if len(full.Criteria) > 0 {
			lines = append(lines, mutedStyle.Render("checklist"))
			for _, c := range full.Criteria {
				lines = append(lines, fmt.Sprintf("  %s  %s", c.Kind, trunc(oneLine(c.Text), width-10)))
			}
			lines = append(lines, "")
		}
	}
	if len(full.Subtasks) > 0 {
		if full.SubmittedCheck != nil && *full.SubmittedCheck != "" {
			lines = append(lines, "final acceptance  "+oneLine(*full.SubmittedCheck))
		}
		lines = append(lines, mutedStyle.Render("subtasks"))
		done := 0
		for _, sub := range full.Subtasks {
			if sub.Status == "complete" {
				done++
			}
			mark := sub.Status
			if sub.Held {
				mark = "held"
			}
			if sub.NeedsInput {
				mark = "needs input"
			}
			prefix := "  "
			if sub.ID == m.childID {
				prefix = "> "
			}
			lines = append(lines, fmt.Sprintf("%s%s  %s  %s  %s", prefix, sub.Key, mark, sub.Profile, sub.Harness))
		}
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("  %d of %d landed", done, len(full.Subtasks))))
		lines = append(lines, "")
	}
	if m.activity {
		lines = append(lines, mutedStyle.Render("phases"))
		for _, p := range full.Phases {
			line := fmt.Sprintf("  %-16s %-11s %s", p.Phase, p.Status, phaseDur(p))
			if p.CommitID != "" {
				line += "  " + shortHash(p.CommitID)
			}
			lines = append(lines, colorStatus(p.Status).Render(line))
			if ev := oneLine(p.Evidence); ev != "" && (p.Status == "failed" || p.Phase == "merge_acceptance" || p.Phase == "acceptance") {
				lines = append(lines, mutedStyle.Render(trunc("    "+ev, width)))
			}
		}
		for _, att := range m.snap.Merges {
			if att.ParentID != full.ID {
				continue
			}
			lines = append(lines, mutedStyle.Render(fmt.Sprintf("merge %s  expected %s  landing %s", att.Status, shortHash(att.ExpectedCommit), shortHash(att.LandingCommit))))
		}
	}
	start := min(m.scroll, max(0, len(lines)-limit))
	visible := lines[start:min(len(lines), start+limit)]
	for i := range visible {
		visible[i] = trunc(visible[i], width)
	}
	return strings.Join(visible, "\n")
}

func (m Model) helpView(width int) string {
	text := []string{
		" /                 browse commands · ↑↓ select · Tab complete · Enter choose",
		" o                 expand live output in task details",
		" /parallel         choose how many tasks can work at once",
		" /merge            choose automatic or manual merge approval",
		" /prompts          customize instructions for a phase",
		" /tokens           see all project token totals by model",
		" /motion           turn the activity animation on or off",
		" /setup            choose your assistants, models, and effort",
		" /mode             choose Vibes, Vibing, or Vibe Maxing",
		" /branch <name>    target branch for the next prompt",
		" /check <command>  acceptance command for the next prompt",
		" /check            clear the acceptance override",
		" tab               switch focus or select the next ready subtask in detail",
		" enter             submit a prompt, or open a task",
		" m                 request merge",
		" Enter             reply to the selected question in task details",
		" a                 accept the proposed next step",
		" r                 retry the selected task from the list",
		" q                 quit the TUI; the worker keeps running",
		"",
		" Work runs the command in .vibeq/config.json. Acceptance checks are",
		" deterministic commands and run again on the landing commit.",
	}
	var b strings.Builder
	for _, line := range text {
		b.WriteString(trunc(line, width))
		b.WriteString("\n")
	}
	return b.String()
}

func (m Model) footer() string {
	check := "check: config"
	if m.check != "" {
		check = "check: " + m.check
	}
	focus := "prompt"
	if m.focus == focusList {
		focus = "list"
	}
	if m.detail {
		focus = "detail"
		if m.outputFull {
			return "↑↓ scroll · Space follow latest · Esc back to task"
		}
		if m.revisionID != "" {
			if strings.HasPrefix(m.revisionID, "follow:") {
				return "Enter submit follow-up · Esc cancel"
			}
			if strings.HasPrefix(m.revisionID, "chat:") {
				return "Enter send message · Esc cancel"
			}
			return "Enter send revision · Esc cancel"
		}
		if in, ok := m.question(); ok {
			hint := "Enter reply"
			last := in.LastTurn()
			if last.Role == "user" {
				hint = "Waiting for your assistant"
			}
			if in.Phase == "plan" || in.BlockedTransition == "rework_plan" {
				if last.Role == "" || last.Role == "notice" || last.Proposal != "" {
					if last.Action == "revise_plan" {
						hint += " · a request new plan"
					} else {
						hint += " · a approve plan"
					}
				}
				if last.Role != "user" {
					hint += " · e revise"
				}
			} else if last.Role == "assistant" && last.Proposal != "" {
				hint += " · a agree"
			} else if last.Role == "notice" {
				hint += " · r retry"
			}
			if len(m.openQuestions()) > 1 {
				hint += " · Tab next question"
			}
			return hint + " · l details · Esc list"
		}
		if task := m.selected(); task != nil && len(task.Subtasks) > 0 {
			if sub := m.selectedChild(task); sub != nil && readyToMerge(*sub) {
				return "m merge " + sub.Key + " · tab next ready subtask · o output · l activity · f follow-up · esc list"
			}
			return "o output · f follow-up · l activity · tab select ready subtask · esc list"
		}
		if task := m.selected(); task != nil && task.Status == "merge_pending" && !task.MergeRequested {
			return "m request merge · o output · l activity · f follow-up · esc list"
		}
		return "o output · f follow-up · l activity · ↑↓ scroll · esc list"
	}
	if focus == "list" {
		return "Enter open · ↑↓ select · Tab prompt"
	}
	if m.check != "" {
		return check + " · Enter submit · Tab tasks"
	}
	return "Enter submit · / commands · Tab tasks"
}

func orderIDs(preferred string, tasks []store.Task) []string {
	var ids []string
	for _, branch := range branchOrder(preferred, tasks) {
		for _, g := range groupBranch(branch, tasks) {
			for _, task := range g.tasks {
				ids = append(ids, task.ID)
			}
		}
	}
	return ids
}

type taskGroup struct {
	key   string
	tasks []store.Parent
}

func branchOrder(preferred string, tasks []store.Task) []string {
	seen := map[string]bool{}
	var rest []string
	for _, task := range tasks {
		if seen[task.TargetBranch] {
			continue
		}
		seen[task.TargetBranch] = true
		if task.TargetBranch != preferred {
			rest = append(rest, task.TargetBranch)
		}
	}
	slices.Sort(rest)
	if preferred == "" {
		return rest
	}
	return append([]string{preferred}, rest...)
}

func groupBranch(branch string, tasks []store.Task) []taskGroup {
	order := []string{"needs_input", "running", "merge_pending", "queued", "complete", "failed"}
	buckets := map[string][]store.Parent{}
	for _, task := range tasks {
		if task.TargetBranch != branch {
			continue
		}
		k := groupKey(task.Parent)
		buckets[k] = append(buckets[k], task.Parent)
	}
	var out []taskGroup
	for _, key := range order {
		items := buckets[key]
		if len(items) == 0 {
			continue
		}
		slices.SortFunc(items, func(a, b store.Parent) int {
			return strings.Compare(a.CreatedAt, b.CreatedAt)
		})
		out = append(out, taskGroup{key: key, tasks: items})
	}
	return out
}

func groupKey(p store.Parent) string {
	if p.NeedsInput {
		return "needs_input"
	}
	switch p.Status {
	case "running", "merge_pending", "queued", "complete", "failed":
		return p.Status
	default:
		return "failed"
	}
}

func statusLabel(key string) string {
	switch key {
	case "needs_input":
		return "needs input"
	case "merge_pending":
		return "merge pending"
	default:
		return strings.ReplaceAll(key, "_", " ")
	}
}

func colorStatus(key string) lipgloss.Style {
	switch key {
	case "needs_input", "failed":
		return badStyle
	case "running":
		return warnStyle
	case "merge_pending":
		return pendStyle
	case "complete", "passed":
		return okStyle
	default:
		return mutedStyle
	}
}

func inputsFor(snap store.Snapshot, id string) []store.InputRequest {
	var out []store.InputRequest
	for _, in := range snap.Inputs {
		if in.ParentID == id {
			out = append(out, in)
		}
	}
	return out
}

func age(p store.Parent) string {
	start, err := time.Parse(store.TimeLayout, p.CreatedAt)
	if err != nil {
		return ""
	}
	end := time.Now().UTC()
	if p.Status == "complete" {
		if u, err := time.Parse(store.TimeLayout, p.UpdatedAt); err == nil {
			end = u
		}
	}
	d := end.Sub(start).Round(time.Second)
	if d < time.Second {
		return "<1s"
	}
	return d.String()
}

func phaseDur(p store.PhaseAttempt) string {
	if p.FinishedAt == "" {
		return ""
	}
	start, err1 := time.Parse(store.TimeLayout, p.StartedAt)
	end, err2 := time.Parse(store.TimeLayout, p.FinishedAt)
	if err1 != nil || err2 != nil {
		return ""
	}
	return end.Sub(start).Round(time.Millisecond).String()
}

func tokensOf(task store.Task) int64 {
	var total int64
	for _, n := range task.ModelTokens {
		total += n
	}
	return total
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func trunc(s string, n int) string {
	if n < 1 {
		return ""
	}
	return ansi.Truncate(s, n, "…")
}

func fit(s string, n int) string {
	s = trunc(s, n)
	if pad := n - lipgloss.Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}
