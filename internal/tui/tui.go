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
	limits                   *limitsScreen
	overlaps                 *overlapBrowser
	filter                   cardFilter
	picker                   *filterPicker
	layout                   browseLayout
	reader                   *store.Store
	observedVersion          int64
	lastBranches             time.Time
	notice                   queueNotice
	manager                  *managerState
	priority                 string
	detailBaseID             string
	intake                   *batchEditor
	batches                  *batchBrowser
	batchDraft               string
	pausedBatch              *batchEditor
	summary                  *summaryView
	transcript               *discussionView
	links                    *linkPicker
	detailPath               []string
	followWait               bool
	notifications            *notifyState
	recap                    *recapState
	reading                  store.ReadingPosition
	bots                     *botEditor
	after                    []string
	orderPicker              *orderPicker
	fetchingReview           bool
	delivery                 string
	confirmPublication       string
	publicationReading       *confirmation
	reviews                  *reviewEditor
	assign                   string
	assignments              []suggestion
	preview                  *preview
	changes                  []store.Change
	history                  *historyState
	board                    []lane
	inbox                    inboxState
	queue                    config.QueueSettings
	frame                    int
	motion                   bool
	setup                    *setupEditor
	needsSetup               bool
	editPhase                *phaseEditor
	showTokens               bool
	tokenOffset              int
	repo                     string
	branch                   string
	branches                 []string
	activity                 bool
	timeline                 *timelineState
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
	guide                    *guideState
	flash                    string
	width                    int
	height                   int
}

func New(repo string) Model {
	return NewWithReader(repo, nil)
}

// NewWithReader reuses one observation connection for the terminal's
// lifetime. The caller owns it. Edits always use separate connections.
func NewWithReader(repo string, reader *store.Store) Model {
	ti := textinput.New()
	ti.Placeholder = "Describe a change you want"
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
	m.reader = reader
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
	case alertTestResult:
		if s := m.notifications; s != nil && s == msg.editor {
			s.testing, s.message = false, "Sent a sample. Check this desktop's notifications."
			if msg.err != nil {
				s.message = msg.err.Error()
			}
		}
		return m, nil
	case clientResult:
		if s := m.bots; s != nil && s == msg.editor {
			s.message, s.page, s.busy, s.scroll = msg.message, botDetails, false, 0
			s.verified = msg.verified
		}
		return m, nil
	case refreshedReviewMsg:
		m.finishReviewRefresh(msg)
		return m, nil
	case reviewDeltaMsg:
		m.finishReviewDelta(msg)
		return m, nil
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
		if m.intake != nil {
			m.intake.resize(m.width, m.height)
		}
		if m.editPhase != nil {
			m.editPhase.resize(msg.Width, msg.Height)
		}
		m.width = max(m.width, 1)
		if m.picker != nil {
			m.picker.query.Width = max(1, m.width-7)
		}
		if m.guide != nil {
			m.guide.search.Width = max(1, m.width-7)
		}
		m.prompt.Width = max(1, m.width-4)
		m.revision.Width = max(1, m.width-12)
		if m.reviews != nil {
			m.reviews.url.Width = max(1, m.width-8)
			if m.reviews.revising {
				m.reviews.url.Width = max(1, m.width-10)
			}
		}
		if m.history != nil {
			m.history.search.Width = max(1, m.width-8)
		}
		return m, nil
	case updateNoticeMsg:
		m.updateNotice = string(msg)
		return m, nil
	case tickMsg:
		m.readProject(true)
		m.advanceMeter()
		return m, m.schedule()
	case tea.KeyMsg:
		return m.onKey(msg)
	}
	if m.picker != nil {
		return m.filterInput(msg)
	}
	if m.guide != nil {
		return m.updateGuideSearch(msg)
	}
	if m.intake != nil {
		if m.intake.typing() {
			return m.intakeInput(msg)
		}
		return m, nil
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
	if m.reviews != nil && (m.reviews.adding || m.reviews.revising) {
		var cmd tea.Cmd
		m.reviews.url, cmd = m.reviews.url.Update(msg)
		return m, cmd
	}
	if m.revisionID != "" {
		var cmd tea.Cmd
		m.revision, cmd = m.revision.Update(msg)
		return m, cmd
	}
	if m.history != nil && !m.detail {
		var cmd tea.Cmd
		m.history.search, cmd = m.history.search.Update(msg)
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
	m.clearNotice()
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if m.picker != nil {
		return m.filterInput(msg)
	}
	if m.guide != nil {
		return m.guideKey(msg)
	}
	if m.manager != nil {
		return m.manageKey(msg.String())
	}
	if m.orderPicker != nil {
		return m.orderKey(msg.String())
	}
	if m.intake != nil {
		return m.intakeKey(msg)
	}
	if m.transcript != nil {
		return m.transcriptKey(msg.String())
	}
	if m.bots != nil {
		return m.botKey(msg.String())
	}
	if m.notifications != nil {
		return m.notifyKey(msg.String())
	}
	if m.links != nil {
		return m.linkKey(msg.String())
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
	if m.limits != nil && !m.inbox.open {
		return m.limitsKey(msg.String())
	}
	if m.overlaps != nil {
		return m.overlapKey(msg.String())
	}
	if m.inbox.open {
		return m.inboxKey(msg.String())
	}
	if m.batches != nil {
		return m.batchBrowserKey(msg.String())
	}
	if m.recap != nil {
		return m.recapKey(msg.String())
	}
	if m.history != nil {
		return m.historyKey(msg)
	}
	if msg.String() == "f1" || m.focus == focusList && msg.String() == "?" {
		cmd := m.openGuide("")
		return m, cmd
	}
	if msg.String() == "ctrl+f" {
		m.openHistory("", false)
		return m, textinput.Blink
	}
	if m.focus == focusPrompt {
		if msg.Paste && m.prompt.Value() == "" && strings.ContainsAny(string(msg.Runes), "\n\r") && len(engine.SplitRequests(string(msg.Runes))) > 1 {
			m.openBatch(string(msg.Runes))
			return m, nil
		}
		if menu := m.slashMenu(); menu != nil && m.handleSuggestion(menu, msg) {
			return m, nil
		}
		m.slashChoice = ""
		switch msg.String() {
		case "enter":
			return m.submit()
		case "ctrl+o":
			m.pickOrder(false)
			return m, nil
		case "ctrl+n":
			m.openBatch(m.prompt.Value())
			return m, nil
		case "ctrl+s":
			if !strings.HasPrefix(strings.TrimSpace(m.prompt.Value()), "/") {
				m.submitTask(true)
			}
			return m, nil
		case "tab", "esc":
			m.focus = focusList
			m.guide = nil
			m.prompt.Blur()
			return m, nil
		case "ctrl+b":
			m.cycleBranch(1)
			return m, nil
		default:
			var cmd tea.Cmd
			before := m.prompt.Value()
			m.prompt, cmd = m.prompt.Update(msg)
			if strings.HasPrefix(strings.TrimLeft(m.prompt.Value(), " "), "/assign ") && !strings.HasPrefix(strings.TrimLeft(before, " "), "/assign ") {
				m.loadAssignments()
			}
			return m, cmd
		}
	}
	switch msg.String() {
	case "i":
		m.openInbox()
	case "n":
		m.openRecap()
	case "z":
		m.openManager(true)
	case "w":
		m.pickOrder(true)
	case "f":
		cmd := m.openFilter("")
		return m, cmd
	case "b":
		m.setBoard(m.board == nil)
	case "B":
		m.openBatches("")
	case "esc":
		if m.filter.active() {
			m.filter = cardFilter{}
			m.reload()
		} else if m.board != nil {
			m.setBoard(false)
		}
	case "left", "h":
		m.moveLane(-1)
	case "right", "l":
		m.moveLane(1)
	case "home":
		m.cursor = 0
	case "end":
		m.cursor = max(0, len(m.order)-1)
	case "s":
		m.startSaved()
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
	m.refreshFixes()
	task := m.selected()
	if task == nil {
		return
	}
	if !m.detail {
		m.detailBaseID = task.ID
	}
	m.detail = true
	m.confirmPublication = ""
	m.reviews = nil
	m.preview = nil
	m.summary = nil
	m.flash = ""
	m.planChoice = ""
	m.activity = false
	m.timeline = nil
	m.outputFull = false
	m.outputFrozen = false
	m.outputBack = 0
	m.refreshOutput()
	m.refreshSummary()
	m.scroll = 0
	m.childID = ""
	if m.inbox.open {
		d := m.inbox.selected()
		m.planChoice = d.RequestID
		m.childID = d.SubtaskID
	} else {
		m.cycleReadyChild(1)
	}
}

func (m *Model) cycleReadyChild(dir int) {
	task := m.selected()
	if task == nil {
		return
	}
	var ready []string
	for _, sub := range task.Subtasks {
		if sub.AwaitingMerge() {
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
	if m.timeline != nil {
		m.timelineKey(msg.String())
		return m, nil
	}
	if m.confirmPublication != "" {
		return m.confirmPublishKey(msg.String())
	}
	if m.preview != nil {
		if m.preview.closeOnKey(m.repo, msg.String(), m.height) {
			m.preview = nil
		}
		return m, nil
	}
	if m.summary != nil {
		return m.summaryKeypress(msg)
	}
	if m.reviews != nil {
		return m.reviewKey(msg)
	}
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
		case "ctrl+o":
			if strings.HasPrefix(m.revisionID, "follow:") {
				m.followWait = !m.followWait
			}
		case "ctrl+s", "enter":
			if msg.String() == "ctrl+s" && !strings.HasPrefix(m.revisionID, "follow:") {
				return m, nil
			}
			if feedback := strings.TrimSpace(m.revision.Value()); feedback != "" {
				if strings.HasPrefix(m.revisionID, "follow:") {
					m.submitFollowUp(feedback, msg.String() == "ctrl+s")
				} else if strings.HasPrefix(m.revisionID, "edit:") {
					m.sendLocalEdit(feedback)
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
	case "?", "f1":
		cmd := m.openGuide("")
		return m, cmd
	case "esc", "q":
		if len(m.detailPath) > 0 {
			m.detailPath = m.detailPath[:len(m.detailPath)-1]
			m.openDetail()
			return m, nil
		}
		m.detail = false
		return m, nil
	case "i":
		if !m.inbox.open {
			m.openTaskDecision()
		}
	case "z":
		m.openManager(true)
	case "w":
		m.pickOrder(true)
	case "u":
		if d := m.inbox.selected(); m.inbox.open && d.Kind == "publish" {
			m.confirmPublication = d.ID
			m.publicationReading = &confirmation{}
			m.flash = ""
			m.scroll = 0
		}
	case "g":
		if d := m.inbox.selected(); m.inbox.open && d.ReviewURL != "" {
			cmd := m.fetchReview(d.ParentID, d.ReviewURL)
			return m, cmd
		}
		m.reload()
	case "s":
		m.startSaved()
	case "p":
		m.editReviews()
	case "v":
		if m.selected() != nil {
			m.summary = &summaryView{}
			m.flash = ""
		}
	case "d":
		m.openPreview()
	case "o":
		m.outputFull = true
		m.refreshOutput()
	case "l":
		m.activity = !m.activity
		m.reload()
		m.scroll = 0
	case "t":
		m.openTimeline()
	case "x":
		if in, ok := m.question(); ok && in.Conflict != nil && in.AwaitingReply() {
			m.askForFix(in)
		}
	case "f":
		if task := m.selected(); task != nil {
			m.revisionID = "follow:" + task.ID
			m.followWait = task.Status != "complete"
			m.flash = ""
			m.revision = textinput.New()
			m.revision.CharLimit = 4000
			m.revision.Prompt = "Follow-up> "
			m.revision.Placeholder = "Describe the next change"
			m.revision.Width = max(1, m.width-12)
			return m, m.revision.Focus()
		}
	case "R":
		m.pickLink()
	case "B":
		if t := m.selected(); t != nil && t.Batch != nil && m.batches == nil && m.history == nil && m.recap == nil && !m.inbox.open && len(m.detailPath) == 0 {
			m.openBatches(t.Batch.ID)
		}
	case "enter", "c":
		if in, ok := m.question(); ok {
			cmd := m.composeReply(in)
			return m, cmd
		}
	case "a", "e":
		m.refreshFixes()
		if d, ok := m.editableChange(); msg.String() == "e" && ok {
			cmd := m.editLocal(d)
			return m, cmd
		}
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
		if m.inbox.open {
			return m, nil
		}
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
		if d := m.inbox.selected(); m.inbox.open && d.Action == "verify" {
			m.queuePublication(d)
			return m, nil
		}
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
	m.submitTask(false)
	return m, nil
}

func (m *Model) submitTask(later bool) {
	text := strings.TrimSpace(m.prompt.Value())
	if text == "" {
		m.flash = "Describe the change to save first"
		return
	}
	if config.NeedsSetup(m.repo) {
		m.OpenSetup()
		if m.setup != nil {
			m.setup.message = "Save your assistant settings, then submit your task."
		}
		return
	}
	id, err := engine.SubmitRequest(m.repo, engine.Request{Priority: m.priority, Branch: m.branch, Prompt: text, Check: m.check, Mode: m.mode, Backlog: later, Assign: m.assign, Delivery: m.delivery, After: m.after})
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.prompt.SetValue("")
	m.check = ""
	m.priority = ""
	m.assign = ""
	m.after = nil
	m.delivery = ""
	m.flash = "Request queued · " + taskName(text)
	if later {
		m.flash = "Saved to Backlog · Tab to view · s to start"
		m.rememberNotice(id, "save")
	} else {
		m.rememberNotice(id, "start")
	}
	m.reload()
	if idx := slices.Index(m.order, id); idx >= 0 {
		m.cursor = idx
	}
}

func (m *Model) startSaved() {
	t := m.selected()
	if t == nil || t.Status != "backlog" {
		return
	}
	if err := m.applyQueueChange(t.Parent, store.QueueChange{Action: "start"}); err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "Queued · " + taskName(t.Prompt)
	m.rememberNotice(t.ID, "start")
	m.reload()
}

func (m *Model) applySlash(text string) {
	fields := strings.SplitN(strings.TrimSpace(text), " ", 2)
	arg := ""
	if len(fields) == 2 {
		arg = strings.TrimSpace(fields[1])
	}
	switch fields[0] {
	case "/manage":
		m.openManager(false)
	case "/priority":
		p, err := store.Priority(arg)
		if err != nil {
			m.flash = err.Error()
			break
		}
		m.priority = p
		if p == "normal" {
			m.priority = ""
		}
		m.flash = "Next request · " + p + " priority"
	case "/batch":
		m.openBatch(arg)
	case "/batches":
		m.openBatches(arg)
	case "/deliver":
		m.chooseDelivery(arg)
	case "/after":
		m.pickOrder(false)
	case "/assign":
		m.assign = arg
		m.flash = "Next task · " + arg
		if arg == "project" {
			m.assign = ""
		}
		if arg == "auto" {
			m.flash = "VibeQ will assign the next task. Choose Vibes to review the plan first."
		}
	case "/prs":
		m.openHistory(arg, true)
	case "/history":
		m.openHistory(arg, false)
	case "/discussion":
		m.findTranscript(arg)
	case "/recap":
		m.openRecap()
	case "/notify":
		m.openNotifications()
	case "/limits":
		m.openLimits()
	case "/filter":
		m.openFilter(arg)
	case "/board":
		m.setBoard(true)
	case "/list":
		m.setBoard(false)
	case "/inbox":
		m.openInbox()
	case "/overlaps":
		m.openOverlaps()
	case "/queue":
		m.openInbox()
		m.inbox.queue, m.inbox.cursor = m.snap.DeliveryQueue(), 0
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
	case "/conflicts":
		policy := arg
		if policy == "ask" {
			policy = "needs_input"
		}
		if err := config.SaveConflicts(m.repo, policy); err != nil {
			m.flash = err.Error()
			return
		}
		m.queue.ConflictPolicy = policy
		m.flash = "New local conflicts · Ask me how to resolve them"
		if policy == "propose" {
			m.flash = "New local conflicts · Propose a fix for my approval"
		}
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
	case "/bots":
		m.openBots()
	case "/help", "/h":
		m.openGuide(arg)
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
		m.guide = nil
	default:
		m.flash = "unknown command " + fields[0]
	}
}

func (m *Model) requestMerge() {
	if d := m.inbox.selected(); m.inbox.open && d.Action == "merge_github" {
		m.editReviews()
		if r := m.reviews; r != nil && r.canMerge() {
			r.viewing = true
			r.confirm = "merge"
		}
		return
	}
	if m.inbox.open && m.inbox.selected().Kind != "merge" {
		return
	}
	if _, open := m.question(); open && m.detail {
		m.flash = "Open Needs me to choose a specific merge"
		return
	}
	task := m.selected()
	if task == nil {
		m.flash = "no task selected"
		return
	}
	id, label := task.ID, taskName(task.Prompt)
	if len(task.Subtasks) > 0 {
		if !m.detail {
			m.openDetail()
			return
		}
		sub := m.selectedChild(task)
		if sub == nil || !sub.AwaitingMerge() {
			m.flash = "Select a ready subtask with tab"
			return
		}
		id, label = sub.ID, oneLine(outputText(sub.Key))+" · "+label
	}
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	idx := slices.IndexFunc(m.inbox.items, func(d store.Decision) bool {
		return d.Kind == "merge" && d.ParentID == task.ID && (d.SubtaskID == id || d.SubtaskID == "" && id == task.ID)
	})
	if idx == -1 {
		m.flash = "This task is not waiting for merge approval"
		return
	}
	if err := st.ApproveMerge(m.inbox.items[idx]); err != nil {
		m.reload()
		m.flash = err.Error()
		return
	}
	m.flash = "Local merge requested · " + label
	m.rememberNotice(id, "merge")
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
	m.readProject(false)
}

func (m *Model) refreshFixes() {
	if engine.RefreshFixTargets(m.repo, m.snap) {
		m.refreshInbox()
	}
}

func (m *Model) readProject(poll bool) {
	if m.notifications != nil {
		m.notifications.update(m.repo)
	}
	if s := m.bots; s != nil && s.page == botDetails {
		s.status = s.p.ListenerStatus(m.repo)
	}
	if settings, err := config.ReadQueue(m.repo); err == nil {
		m.queue = settings
		if m.limits != nil {
			m.limits.loadSettings(m.queue)
		}
	}
	prev := ""
	if m.cursor >= 0 && m.cursor < len(m.order) {
		prev = m.order[m.cursor]
	}
	checkBranches := !poll || time.Since(m.lastBranches) > 4*time.Second
	if checkBranches {
		if len(m.snap.Tasks) == 0 {
			m.needsSetup = config.NeedsSetup(m.repo)
		}
		if branches, err := gitx.Branches(m.repo); err == nil {
			m.branches = branches
			m.lastBranches = time.Now()
		}
	}
	st := m.reader
	var version int64
	if st == nil {
		var err error
		st, err = store.Open(m.repo)
		if err != nil {
			m.flash = err.Error()
			return
		}
		defer st.Close()
	} else {
		// Read the counter first. A write during the snapshot must cause
		// another read on the next tick. Output files can grow independently.
		var err error
		version, err = st.DataVersion()
		if err == nil && poll && version != 0 && version == m.observedVersion {
			if checkBranches {
				m.refreshFixes()
			}
			m.refreshOutput()
			return
		}
	}
	snap, err := st.Snapshot()
	if err != nil {
		m.flash = err.Error()
		return
	}
	m.snap = snap
	engine.RefreshFixTargets(m.repo, m.snap)
	if m.limits != nil {
		m.limits.update(m.snap, m.queue)
	}
	m.observedVersion = version
	m.refreshedQueue()
	if reading, err := st.ReadingPosition(); err == nil {
		m.reading = reading
	}
	m.refreshInbox()
	m.arrangeCards(prev)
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
	var id string
	if m.detail && !m.inbox.open && len(m.detailPath) > 0 {
		id = m.detailPath[len(m.detailPath)-1]
	} else if m.history != nil {
		id = m.history.selectedID()
	} else if m.inbox.open {
		id = m.inbox.selected().ParentID
	} else if m.batches != nil {
		id = m.batches.selected
	} else if m.recap != nil {
		id = m.recap.selected().ID
	} else if m.detail && m.detailBaseID != "" {
		id = m.detailBaseID
	} else if m.cursor >= 0 && m.cursor < len(m.order) {
		id = m.order[m.cursor]
	}
	if id == "" {
		return nil
	}
	for i := range m.snap.Tasks {
		if m.snap.Tasks[i].ID == id {
			return &m.snap.Tasks[i]
		}
	}
	return nil
}

func (m Model) View() string {
	if m.overlaps != nil {
		return m.overlaps.view(m.width, m.height)
	}
	if m.picker != nil {
		return m.picker.view(m.width, m.height)
	}
	if m.guide != nil {
		return m.guide.view(m.width, m.height)
	}
	if m.manager != nil {
		return m.manageView()
	}
	if m.orderPicker != nil {
		return m.orderPicker.view(m.width, m.height)
	}
	if m.intake != nil {
		return m.intake.view(m.width, m.height)
	}
	if m.batches != nil && !m.detail && !m.inbox.open {
		return m.batchesView()
	}
	if m.limits != nil && !m.detail && !m.inbox.open {
		return m.limits.view(m.width, m.height, m.queue.ParallelTasks)
	}
	if m.detail && m.summary != nil && m.preview == nil && m.selected() != nil {
		return m.quickReview()
	}
	if m.transcript != nil {
		return m.transcript.view(m.width, m.height)
	}
	if m.links != nil {
		return m.links.view(m.width, m.height)
	}
	if m.notifications != nil {
		return m.notifications.view(m.width, m.height)
	}
	if m.bots != nil {
		return m.bots.view(m.repo, m.width, m.height)
	}
	if m.editPhase != nil {
		return m.editPhase.view(m.width)
	}
	if m.showTokens {
		return m.tokenView()
	}
	if m.setup != nil {
		return m.setup.view(m.width, m.height)
	}
	if m.recap != nil && !m.detail && !m.inbox.open {
		return m.recapView()
	}
	width := m.width
	header := m.header(width)
	if !m.detail && m.slashMenu() == nil && m.height >= 8 {
		if m.history != nil && m.history.prsOnly {
			header += "\n" + titleStyle.Render(trunc(fmt.Sprintf("Pull requests · %d links · All branches", len(m.history.results)), width))
		} else if m.history != nil {
			header += "\n" + titleStyle.Render(trunc(m.history.heading(width), width))
		} else if m.inbox.open {
			header += "\n" + titleStyle.Render(trunc(m.inboxHeading(), width))
		} else if m.filter.active() {
			view := "List"
			if m.board != nil {
				view = "Board"
			}
			label := fmt.Sprintf("%s · %d of %d · Filter · %s", view, len(m.order), m.layout.total, m.filter.label())
			if width < 40 {
				label = fmt.Sprintf("Filter · %d/%d · %s", len(m.order), m.layout.total, m.filter.label())
			}
			header += "\n" + pendStyle.Render(trunc(label, width))
		} else if m.board != nil {
			header += "\n" + titleStyle.Render(trunc(fmt.Sprintf("Board · %d tasks · All branches", len(m.order)), width))
		} else if len(m.snap.Tasks) > 0 {
			header += "\n" + mutedStyle.Render(m.tokenLine(width))
		}
	}
	if m.updateNotice != "" {
		header += "\n" + titleStyle.Render(trunc(m.updateNotice, width))
	}
	if m.flash != "" {
		header += "\n" + warnStyle.Render(trunc(oneLine(m.flash), width))
	}
	entry := m.prompt.View()
	if m.history != nil {
		entry = m.history.search.View()
	} else if m.inbox.open {
		entry = ""
		if d := m.inbox.selected(); d.Action == "propose_fix" {
			entry = warnStyle.Render(trunc(oneLine(outputText(d.Message)), width))
		} else if d.Proposal != "" {
			entry = warnStyle.Render(trunc("Proposed · "+oneLine(outputText(d.Proposal)), width))
		} else if d.Message != "" && m.inbox.queue != nil {
			entry = mutedStyle.Render(trunc(oneLine(outputText(d.Message)), width))
		} else if text := d.Consequence(); text != "" {
			entry = mutedStyle.Render(trunc(oneLine(outputText(text)), width))
		}
	} else if m.focus == focusList && !m.detail {
		entry = ""
		if draft := m.prompt.Value(); strings.TrimSpace(draft) != "" {
			entry = pendStyle.Render(trunc("Draft · "+oneLine(outputText(draft)), width))
		} else if in, ok := m.question(); ok {
			if in.LastTurn().Role == "user" {
				entry = mutedStyle.Render(trunc("Waiting for your assistant to reply…", width))
			} else {
				entry = warnStyle.Render(trunc("Your input · "+oneLine(outputText(in.Question())), width))
			}
		} else if t := m.selected(); t != nil {
			entry = selectedContext(t, width)
		}
	}
	if m.detail {
		entry = ""
	}
	if m.revisionID != "" {
		entry = m.revision.View()
	}
	keys := m.footer()
	if m.detail && entry == "" && m.height >= 5 {
		var extra string
		extra, keys = detailHints(keys, width)
		entry = mutedStyle.Render(extra)
	} else if m.detail || m.inbox.open || m.history != nil {
		keys = shortcutHint(keys, width)
	}
	footer := []string{
		ruleStyle.Render(strings.Repeat("─", width)),
		trunc(entry, width),
		mutedStyle.Render(trunc(keys, width)),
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
			footer[len(footer)-1] = mutedStyle.Render(shortcuts(width, "↑↓ select", "Enter choose", "Esc cancel", "Tab complete"))
		}
	}
	var body string
	switch {
	case limit == 0:
	case m.detail && m.timeline != nil:
		body = m.timeline.view(width, limit)
	case m.detail && m.preview != nil:
		body = m.preview.view(width, limit)
	case m.detail && m.reviews != nil:
		body = m.reviews.view(width, limit)
	case m.detail && m.confirmPublication != "":
		body = m.publishView(width, limit)
	case m.detail && m.outputFull:
		body = m.outputView(width, limit)
	case m.detail:
		body = m.detailView(width, limit)
	case m.history != nil:
		body = m.history.view(width, limit)
	case m.inbox.open:
		body = m.inboxView(width, limit)
	case m.filter.active() && len(m.order) == 0:
		body = mutedStyle.Render(trunc("No matching cards. Press f to adjust or Esc to clear the filter.", width))
	case m.board != nil:
		body = m.boardView(width, limit)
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
	if !m.detail && !m.inbox.open && len(m.inbox.items) > 0 {
		context += " · " + m.inboxHeading()
	}
	if !m.detail && !m.inbox.open && m.history == nil && m.reading.Latest > m.reading.Seen {
		context += " · New /recap"
	}
	browsing := !m.detail && m.slashMenu() == nil
	expanded := width >= 58 && m.height >= 18 && browsing
	frame := 0
	if browsing {
		frame = m.frame
	}
	return masthead(context, width, expanded, frame)
}

func (m Model) detailView(width, limit int) string {
	full := m.selected()
	if full == nil {
		return mutedStyle.Render("No task selected.")
	}
	var lines []string
	by := full.Assignee()
	if full.Requester != "" {
		by = full.Requester + " → " + by
	}
	detailStatus := statusLabel(groupKey(full.Parent))
	if full.WaitingForAssistant || full.Hosted() || full.Call != nil && full.Call.Waiting() {
		detailStatus = full.Progress()
	}
	if full.Manageable() && full.Priority != "normal" && full.Priority != "" {
		detailStatus += " · " + full.Priority + " priority"
	}
	lines = append(lines, titleStyle.Render(taskName(full.Prompt)), colorStatus(groupKey(full.Parent)).Render(oneLine(outputText(detailStatus+" · "+full.TargetBranch)))+" · "+oneLine(outputText(by)), "")
	if c := full.Call; c != nil {
		lines[len(lines)-1] = pendStyle.Render(limitName(c.Name) + " · " + stepLabel(c.Step) + " · " + callTime(*c, time.Now()) + " · /limits")
	}
	if b := full.Batch; b != nil && b.Success != "" {
		lines = append(lines, pendStyle.Render(trunc("Goal · "+oneLine(outputText(b.Success)), width)))
	}
	for _, prereq := range full.Prerequisites {
		label := "Waiting for "
		if prereq.Status == "complete" {
			label = "✓ Merged · "
		}
		if prereq.Status == "backlog" {
			label = "Start in Backlog · "
		}
		if prereq.Status == "paused" {
			label = "Resume in /manage · "
		}
		if prereq.NeedsInput {
			label = "Needs input · "
		}
		lines = append(lines, pendStyle.Render(trunc(label+oneLine(outputText(prereq.Title)), width)))
	}
	question, open := m.question()
	if full.Hosted() {
		lines = append(lines, m.deliveryLines(*full, width)...)
	}
	if m.inbox.open && m.inbox.selected().Kind == "merge" {
		d := m.inbox.selected()
		msg := "Merge into " + d.Branch
		if d.SubtaskKey != "" {
			msg = "Merge " + d.SubtaskKey + " into " + d.Branch
		}
		lines = append(lines, pendStyle.Render(oneLine(outputText(msg))), "")
	}
	if open {
		lines = append(lines, m.questionLines(question, width)...)
		lines = append(lines, "")
	}
	if m.inbox.open {
		d := m.inbox.selected()
		if d.Kind == "watch" {
			lines = append(lines, pendStyle.Render(trunc(oneLine(outputText(d.Message)), width)))
		}
		for _, text := range []string{d.Consequence(), d.Impact()} {
			if text != "" {
				lines = append(lines, mutedStyle.Render(trunc(oneLine(outputText(text)), width)))
			}
		}
	}
	if note := m.revisionNotice(*full); note != "" {
		lines = append(lines, warnStyle.Render(note))
	}
	lines = append(lines, strings.Split(lipgloss.NewStyle().Width(width).Render(m.changeSummary), "\n")...)
	for _, pr := range full.Reviews {
		if m.inbox.open && m.inbox.selected().Project != "" && pr.URL != m.inbox.selected().ReviewURL {
			continue
		}
		line := "PR · reported " + pr.State + " · " + pr.URL
		if pr.GitHub != nil || pr.SyncError != "" || pr.ManagedID != "" {
			line = pr.SearchText()
		}
		lines = append(lines, mutedStyle.Render(oneLine(outputText(line))))
	}
	if summary := m.reviewScope(*full).CheckSummary(); summary != "" {
		lines = append(lines, summary+mutedStyle.Render("  v review"))
		if note := m.reviewScope(*full).CheckLimit(); note != "" {
			lines = append(lines, strings.Split(ansi.Hardwrap(ansi.Wordwrap(warnStyle.Render(note), width, ""), width, true), "\n")...)
		}
	}
	if len(full.Related) > 0 && !m.inbox.open {
		name := full.Related[0].Label() + " · " + oneLine(outputText(full.Related[0].Title))
		if len(full.Related) > 1 {
			name = fmt.Sprintf("%d related requests", len(full.Related))
		}
		lines = append(lines, pendStyle.Render("R open · "+name))
	}
	if b := full.Batch; b != nil && !m.inbox.open {
		shortcut := ""
		if m.batches == nil && m.history == nil && m.recap == nil && len(m.detailPath) == 0 {
			shortcut = " · B open batch"
		}
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("Batch %s · %d of %d%s", b.ID, b.Position, b.Size, shortcut)))
	}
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
		if m.timeline != nil {
			if m.timeline.questionRef() > 0 {
				return "Enter discussion · ↑↓ browse · Tab highlights/all steps · Esc back"
			}
			return "↑↓ browse · Tab highlights/all steps · g latest · Esc back"
		}
		if m.confirmPublication != "" {
			return "Enter publish on GitHub · ↑↓ scroll · Esc cancel"
		}
		if m.preview != nil {
			if len(m.preview.changes) > 1 {
				return "↑↓ scroll · Tab next change · Esc back"
			}
			return "↑↓ scroll · PgUp/PgDn page · Esc back"
		}
		if m.reviews != nil {
			return m.reviews.footer()
		}
		if m.outputFull {
			return "↑↓ scroll · Space follow latest · Esc back to task"
		}
		if m.revisionID != "" {
			if strings.HasPrefix(m.revisionID, "follow:") {
				return m.followHint()
			}
			if strings.HasPrefix(m.revisionID, "edit:") {
				return "Enter request changes · Merge waits for your approval · Esc cancel"
			}
			if strings.HasPrefix(m.revisionID, "chat:") {
				if m.replyTo.BlockedTransition == "conflict_fix" {
					return "Enter request a revised fix · Esc cancel"
				}
				return "Enter send message · Esc cancel"
			}
			return "Enter send revision · Esc cancel"
		}
		if t := m.selected(); t != nil && t.Status == "backlog" {
			return "s start task · z manage · w start after · p PRs · Esc back"
		} else if t != nil && t.Status == "paused" {
			return "z manage or resume · w start after · t timeline · Esc back"
		} else if t != nil && t.Status == "cancelled" {
			return "z restore · t timeline · Esc back"
		} else if t != nil && t.Status == "queued" && !t.NeedsInput && !t.Routed {
			return "z manage · w start after · t timeline · Esc back"
		}
		if in, ok := m.question(); ok {
			hint := "Enter reply"
			last := in.LastTurn()
			if last.Role == "user" {
				hint = "Waiting for your assistant"
			}
			if c := in.Conflict; c != nil && last.Role != "user" {
				if in.FixNotice != "" {
					return "x update fix · Enter describe changes · d compare old fix · Esc back"
				}
				if c.Resolution != "" {
					return "d compare · a approve fix · Enter request changes · l details · Esc back"
				}
				if in.BlockedTransition == "conflict_fix" {
					return "Enter describe fix · x try again · d compare · l details · Esc back"
				}
				hint += " · x propose a fix"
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
			if len(m.changes) > 0 {
				hint += " · d changes"
			}
			return hint + " · l details · Esc back"
		}
		if m.inbox.open && m.inbox.selected().Kind == "watch" {
			hint := "t timeline · l activity · o output · Esc queue"
			if m.inbox.selected().ReviewURL != "" {
				hint = "p PRs · " + hint
			}
			if len(m.changes) > 0 {
				hint = "d changes · " + hint
			}
			return hint
		}
		if m.inbox.open && m.inbox.selected().Project != "" {
			return m.publicationFooter()
		}
		if m.inbox.open {
			return "m approve merge · e revise · v review · d changes · p PRs · o output · Esc inbox"
		}
		if task := m.selected(); task != nil && task.Hosted() {
			return "i decisions · p PRs · d changes · t timeline · o output · l activity · Esc back"
		}
		if task := m.selected(); task != nil && len(task.Subtasks) > 0 {
			if sub := m.selectedChild(task); sub != nil && sub.AwaitingMerge() {
				return "m merge " + sub.Key + " · e revise · d changes · tab next ready subtask · Esc back"
			}
			return "d changes · p PRs · o output · f follow-up · l activity · tab select subtask · Esc back"
		}
		if task := m.selected(); task != nil && task.Status == "merge_pending" && !task.MergeRequested {
			return "m request merge · e revise · d changes · p PRs · o output · f follow-up · Esc"
		}
		if len(m.changes) > 0 {
			return "d changes · p PRs · t timeline · o output · f follow-up · l activity · Esc back"
		}
		return "p PRs · t timeline · o output · f follow-up · l activity · ↑↓ scroll · Esc back"
	}
	if m.history != nil {
		if m.history.prsOnly {
			return "↑↓ select · Enter open · Ctrl+G fetch GitHub · Ctrl+R reload · Esc back"
		}
		if m.history.questionRef() > 0 {
			return "Ctrl+T discussion · Tab filter · ↑↓ select · Enter task · Ctrl+R refresh · Esc"
		}
		return "Tab filter · ↑↓ select · Enter open · Ctrl+R refresh · Esc back"
	}
	if m.inbox.open {
		tab := "Tab merge queue"
		if m.inbox.queue != nil {
			tab = "o shared files · Tab Needs me"
		}
		if m.width < 66 {
			tab = "Tab queue"
			if m.inbox.queue != nil {
				tab = "Tab inbox · o overlaps"
			}
			if m.inbox.length() == 0 {
				return tab + " · g refresh · Esc back"
			}
			return "Enter open · " + tab + " · ↑↓ move · Esc back"
		}
		if m.inbox.length() == 0 {
			return tab + " · Esc back · g refresh"
		}
		return "Enter review · ↑↓ select · " + tab + " · Esc back"
	}
	if focus == "list" {
		return m.browseKeys()
	}
	if m.assign != "" || m.priority != "" || m.delivery != "" || len(m.after) > 0 {
		hint := "Next"
		if m.priority != "" {
			hint += " · " + m.priority + " priority"
		}
		if len(m.after) > 0 {
			hint += fmt.Sprintf(" · After %d · Ctrl+O change", len(m.after))
		}
		if m.assign != "" {
			hint += " · " + m.assign
		}
		if m.delivery == store.DeliverReview {
			hint += " · Open PRs"
		}
		if m.delivery == store.DeliverGitHub {
			hint += " · Wait for GitHub"
		}
		if m.check != "" {
			hint += " · " + check
		}
		return hint + " · Enter submit · Ctrl+S later · /assign change"
	}
	if m.check != "" {
		return check + " · Enter submit · Tab tasks"
	}
	return shortcuts(m.width, "Enter submit", "Ctrl+S later", "Tab tasks", "F1 help", "/board", "/inbox", "/ tools", "Ctrl+F find")
}

func groupKey(p store.Parent) string {
	if p.NeedsInput {
		return "needs_input"
	}
	switch p.Status {
	case "running", "merge_pending", "review", "queued", "backlog", "paused", "cancelled", "published", "complete", "failed":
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
	case "merge_pending", "review":
		return pendStyle
	case "complete", "published", "passed":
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
