// Package tui is the vibeQ terminal interface.
// It reads and writes the shared SQLite store. A separate worker process
// performs git operations and harness commands.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

const (
	focusPrompt = iota
	focusList
)

type tickMsg struct{}

type Model struct {
	repo       string
	branch     string
	branches   []string
	check      string
	profile    string
	discovered []string
	focus      int
	prompt     textinput.Model
	snap       store.Snapshot
	order      []string
	cursor     int
	detail     bool
	scroll     int
	help       bool
	flash      string
	width      int
	height     int
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("111"))
	mutedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("215"))
	badStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	pendStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("111"))
	selStyle   = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("255"))
	ruleStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
)

func New(repo string) Model {
	ti := textinput.New()
	ti.Placeholder = "Describe a change to land on this branch"
	ti.Prompt = "> "
	ti.CharLimit = 4000
	ti.Width = 72
	ti.Focus()
	m := Model{repo: repo, prompt: ti, width: 80, height: 24, focus: focusPrompt, branch: "main"}
	if b, err := gitx.CurrentBranch(repo); err == nil {
		m.branch = b
	} else if branches, err := gitx.Branches(repo); err == nil && len(branches) > 0 {
		m.branch = branches[0]
	}
	m.reload()
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.schedule())
}

func (m Model) schedule() tea.Cmd {
	return tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 20 {
			m.width = 20
		}
		m.prompt.Width = m.width - 4
		return m, nil
	case tickMsg:
		m.reload()
		return m, m.schedule()
	case tea.KeyMsg:
		return m.onKey(msg)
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
	if m.detail {
		return m.onDetailKey(msg)
	}
	if m.focus == focusPrompt {
		switch msg.String() {
		case "enter":
			return m.submit()
		case "tab", "esc":
			m.focus = focusList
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
		if m.selected() != nil {
			m.detail = true
			m.scroll = 0
		}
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

func (m Model) onDetailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.detail = false
		return m, nil
	case "j", "down":
		m.scroll++
	case "k", "up":
		if m.scroll > 0 {
			m.scroll--
		}
	case "m":
		m.requestMerge()
	case "r":
		m.retry()
	}
	return m, nil
}

func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.prompt.Value())
	m.prompt.SetValue("")
	if text == "" {
		return m, nil
	}
	if strings.HasPrefix(text, "/") {
		m.applySlash(text)
		return m, nil
	}
	id, err := engine.Submit(m.repo, m.branch, text, m.check)
	if err != nil {
		m.flash = err.Error()
		return m, nil
	}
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
	case "/help", "/h":
		m.help = !m.help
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
	st, err := store.Open(m.repo)
	if err != nil {
		m.flash = err.Error()
		return
	}
	defer st.Close()
	if err := st.RequestMerge(task.ID); err != nil {
		m.flash = err.Error()
		return
	}
	m.flash = "merge requested for " + task.ID
	m.reload()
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
	if cfg, err := config.Load(m.repo); err == nil {
		m.discovered = cfg.Discovered
		if cfg.Profile.Name != "" {
			m.profile = cfg.Profile.Name
		}
	}
	m.order = orderIDs(m.branch, snap.Tasks)
	m.cursor = 0
	for i, id := range m.order {
		if id == prev {
			m.cursor = i
			break
		}
	}
}

func (m Model) selected() *store.Parent {
	if m.cursor < 0 || m.cursor >= len(m.order) {
		return nil
	}
	id := m.order[m.cursor]
	for i := range m.snap.Tasks {
		if m.snap.Tasks[i].ID == id {
			return &m.snap.Tasks[i].Parent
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
	width := m.width
	if width < 40 {
		width = 40
	}
	var b strings.Builder
	b.WriteString(m.header(width))
	b.WriteString("\n")
	if m.flash != "" {
		b.WriteString(warnStyle.Render(trunc(m.flash, width)))
		b.WriteString("\n")
	}
	if m.help {
		b.WriteString(m.helpView(width))
	} else if m.detail {
		b.WriteString(m.detailView(width))
	} else {
		b.WriteString(m.listView(width))
	}
	b.WriteString("\n")
	b.WriteString(ruleStyle.Render(strings.Repeat("─", width)))
	b.WriteString("\n")
	b.WriteString(m.prompt.View())
	b.WriteString("\n")
	b.WriteString(mutedStyle.Render(trunc(m.footer(), width)))
	return b.String()
}

func (m Model) header(width int) string {
	name := m.repo
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	left := titleStyle.Render("vibeQ") + "  " + name + "  " + m.branch + "  vibing"
	if m.profile != "" {
		left += "  " + m.profile
	}
	line := trunc(left, width)
	extra := ""
	if len(m.discovered) > 0 {
		extra = "found " + strings.Join(m.discovered, ", ")
	}
	if extra == "" {
		return line
	}
	return line + "\n" + mutedStyle.Render(trunc(extra, width))
}

func (m Model) listView(width int) string {
	if len(m.snap.Tasks) == 0 {
		return mutedStyle.Render("No tasks yet. Write a prompt and press enter.") + "\n"
	}
	var b strings.Builder
	index := 0
	for _, branch := range branchOrder(m.branch, m.snap.Tasks) {
		groups := groupBranch(branch, m.snap.Tasks)
		if len(groups) == 0 {
			continue
		}
		b.WriteString(titleStyle.Render(branch))
		b.WriteString("\n")
		for _, g := range groups {
			b.WriteString("  ")
			b.WriteString(colorStatus(g.key).Render(statusLabel(g.key)))
			b.WriteString("\n")
			for _, task := range g.tasks {
				line := fmt.Sprintf("    ● %s", trunc(oneLine(task.Prompt), width/2))
				meta := statusLabel(groupKey(task))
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
				if index == m.cursor && m.focus == focusList {
					row = selStyle.Render(fit(line+"  "+meta, width))
				}
				b.WriteString(row)
				b.WriteString("\n")
				if task.NeedsInput {
					for _, in := range inputsFor(m.snap, task.ID) {
						b.WriteString(badStyle.Render(trunc("      "+in.Summary, width)))
						b.WriteString("\n")
					}
				}
				index++
			}
		}
	}
	return b.String()
}

func (m Model) detailView(width int) string {
	task := m.selected()
	if task == nil {
		return mutedStyle.Render("No task selected.") + "\n"
	}
	full, ok := m.taskByID(task.ID)
	if !ok {
		return mutedStyle.Render("Task disappeared.") + "\n"
	}
	var lines []string
	lines = append(lines, titleStyle.Render(oneLine(full.Prompt)))
	lines = append(lines, mutedStyle.Render(fmt.Sprintf("%s  %s  %s  base %s", full.ID, statusLabel(groupKey(full.Parent)), full.TargetBranch, shortHash(full.BaseCommit))))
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
	if len(full.Subtasks) > 0 {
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
			lines = append(lines, fmt.Sprintf("  %s  %s  %s  %s", sub.Key, mark, sub.Profile, sub.Harness))
		}
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("  %d of %d landed", done, len(full.Subtasks))))
		lines = append(lines, "")
	}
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
	ins := inputsFor(m.snap, full.ID)
	if len(ins) > 0 {
		lines = append(lines, "")
		lines = append(lines, badStyle.Render("needs input"))
		for _, in := range ins {
			lines = append(lines, badStyle.Render(trunc("  "+in.Summary, width)))
			if in.Evidence != "" {
				for _, line := range strings.Split(strings.TrimSpace(in.Evidence), "\n") {
					lines = append(lines, trunc("  "+line, width))
				}
			}
			lines = append(lines, mutedStyle.Render("  r  retry"))
		}
	}
	for _, att := range m.snap.Merges {
		if att.ParentID != full.ID {
			continue
		}
		lines = append(lines, mutedStyle.Render(fmt.Sprintf("merge %s  expected %s  landing %s", att.Status, shortHash(att.ExpectedCommit), shortHash(att.LandingCommit))))
	}
	start := m.scroll
	if start < 0 || start >= len(lines) {
		start = 0
	}
	end := len(lines)
	limit := m.height - 8
	if limit < 8 {
		limit = 8
	}
	if end-start > limit {
		end = start + limit
	}
	return strings.Join(lines[start:end], "\n") + "\n"
}

func (m Model) helpView(width int) string {
	text := []string{
		" /branch <name>    target branch for the next prompt",
		" /check <command>  acceptance command for the next prompt",
		" /check            clear the acceptance override",
		" tab               move between the prompt and the list",
		" enter             submit a prompt, or open a task",
		" m                 request merge",
		" r                 retry a task that needs input",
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
	}
	return fmt.Sprintf("%s · %s · %s · tab focus · /help", m.branch, check, focus)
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

func tokensOf(task store.Task) int {
	n := 0
	for _, p := range task.Phases {
		if p.Tokens != nil {
			n += *p.Tokens
		}
	}
	return n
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
	if lipgloss.Width(s) <= n {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)) > n-1 {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

func fit(s string, n int) string {
	s = trunc(s, n)
	if pad := n - lipgloss.Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}
