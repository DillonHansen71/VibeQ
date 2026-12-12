package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/engine"
	"vibeq/internal/github"
	"vibeq/internal/store"
)

type refreshedReviewMsg struct {
	task, link string
	err        error
}

// A slow network must never hold up the prompt, inbox or queue controls.
func (m *Model) fetchReview(task, link string) tea.Cmd {
	if m.fetchingReview {
		m.flash = "Already checking GitHub…"
		return nil
	}
	if _, err := github.ParseLink(link); err != nil {
		m.flash = err.Error()
		return nil
	}
	m.fetchingReview = true
	m.flash = "Checking GitHub…"
	repo := m.repo
	return func() tea.Msg {
		_, err := engine.RefreshReviews(context.Background(), repo, task, link)
		return refreshedReviewMsg{task, link, err}
	}
}

func (m *Model) finishReviewRefresh(msg refreshedReviewMsg) {
	m.fetchingReview = false
	if m.history != nil && !m.detail {
		m.loadHistory()
	} else {
		m.reload()
	}
	m.flash = "GitHub review refreshed"
	if msg.err != nil {
		m.flash = msg.err.Error()
	}
	r := m.reviews
	if r == nil || r.task != msg.task || r.editing || r.adding || r.revising || r.confirm != "" || r.cursor >= len(r.links) || r.links[r.cursor].URL != msg.link {
		return
	}
	if task := m.selected(); task != nil && task.ID == r.task {
		i := slices.IndexFunc(task.Reviews, func(pr store.ReviewLink) bool { return pr.URL == msg.link })
		if i < 0 {
			m.reviews = nil
			return
		}
		r.links = task.Reviews
		r.publications = task.Publications
		r.cursor = i
		r.viewing = true
		r.scroll = 0
	}
}

func (r *reviewEditor) footer() string {
	switch {
	case r.confirm == "keep":
		return "Enter set revision aside · ↑↓ read · Esc cancel"
	case r.confirm == "merge":
		return "↑↓ method · Enter queue GitHub merge · PgUp/PgDn read · Esc cancel"
	case r.confirm == "recheck":
		if r.skipChecks {
			return "Enter trust edits without checks · ↑↓ read · Esc cancel"
		}
		return "Enter trust edits and run checks · ↑↓ read · Esc cancel"
	case r.revising:
		if len(r.links[r.cursor].GitHub.Feedback) > 0 {
			return "Tab copy feedback · Enter ask for revision · Esc cancel"
		}
		return "Enter ask for revision · Esc cancel"
	case r.adding:
		return "Enter save link · Esc cancel"
	case r.editing:
		return "↑↓ choose local report · Enter save · Esc cancel"
	case r.viewing:
		if r.publication().CanSetAside() {
			if r.canRevise() {
				return "e try another edit · x set revision aside · g refresh · Esc links"
			}
			return "x set revision aside · g refresh GitHub · Esc links"
		}
		if r.canMerge() {
			return "m merge on GitHub · e ask for revision · g refresh · Esc links"
		}
		if r.canRecheck() {
			return "d preview edits · r review and trust · g refresh · Esc links"
		}
		if r.canRevise() {
			return "e ask for revision · g refresh GitHub · ↑↓ read · Esc links"
		}
		return "↑↓ read · g refresh GitHub · Esc links"
	case r.cursor < len(r.links):
		if r.links[r.cursor].ManagedID != "" {
			return "Enter view feedback · g refresh GitHub · Esc back"
		}
		if _, err := github.ParseLink(r.links[r.cursor].URL); err == nil {
			return "Enter report · g fetch GitHub · v details · Esc back"
		}
	}
	return "↑↓ choose · Enter select · Esc back"
}

func (r *reviewEditor) githubView(width, limit int) string {
	pr := r.links[r.cursor]
	var lines []string
	add := func(line string) {
		wrapped := ansi.Hardwrap(oneLine(outputText(line)), max(1, width), true)
		lines = append(lines, strings.Split(wrapped, "\n")...)
	}
	if pr.SyncError != "" {
		add("Refresh failed · " + pr.SyncError)
	}
	if g := pr.GitHub; g != nil {
		add(g.Title)
		add(g.Head + " → " + g.Base + " · " + shortHash(g.HeadCommit))
		if p := r.publication(); p.Failure != "" {
			add(p.Failure)
		}
		if r.canMerge() {
			add("Ready to merge on GitHub")
		} else if r.canRevise() && g.MergeBarrier() != "" {
			add(g.MergeBarrier())
		}
		if stamp, err := time.Parse(store.TimeLayout, pr.SyncedAt); err == nil {
			add("Last checked " + stamp.Local().Format("2 Jan 2006 · 15:04 MST"))
		}
		if g.Checks == "none" {
			add("No GitHub checks reported")
		}
		if len(g.Failing) > 0 {
			add("Failed · " + strings.Join(g.Failing, ", "))
		}
		add(pr.URL)
		if len(g.Feedback) > 0 {
			lines = append(lines, "")
			add(fmt.Sprintf("Recent feedback · %d", len(g.Feedback)))
			for _, c := range g.Feedback {
				who := c.Author
				if who == "" {
					who = "Reviewer"
				}
				if c.File != "" {
					who += " · " + c.File
				}
				add(who)
				add(c.Body)
				lines = append(lines, "")
			}
		} else {
			add("No recent feedback")
		}
	} else {
		add("Local report · " + pr.State)
		add(pr.URL)
		if _, err := github.ParseLink(pr.URL); err == nil {
			add("Press g to read checks and feedback from GitHub.")
		}
	}
	header := titleStyle.Render(trunc(pr.Label(), width))
	if limit <= 1 {
		return header
	}
	r.scroll = min(r.scroll, max(0, len(lines)-limit+1))
	return header + "\n" + strings.Join(lines[r.scroll:min(len(lines), r.scroll+limit-1)], "\n")
}

type reviewDeltaMsg struct {
	editor    *reviewEditor
	url, head string
	change    store.Change
	err       error
}

func (m *Model) fetchDelta() tea.Cmd {
	r := m.reviews
	repo, task, link := m.repo, r.task, r.links[r.cursor]
	r.loadingDelta = true
	m.flash = "Fetching outside edits…"
	return func() tea.Msg {
		change, err := engine.ReviewDelta(context.Background(), repo, task, link)
		return reviewDeltaMsg{r, link.URL, link.GitHub.HeadCommit, change, err}
	}
}

func (m *Model) finishReviewDelta(msg reviewDeltaMsg) {
	r := m.reviews
	if r == nil || r != msg.editor {
		return
	}
	r.loadingDelta = false
	if !r.viewing || r.confirm != "" || !r.canRecheck() || r.links[r.cursor].URL != msg.url || r.links[r.cursor].GitHub.HeadCommit != msg.head {
		return
	}
	if msg.err != nil {
		m.flash = msg.err.Error()
		return
	}
	m.flash = ""
	m.preview = &preview{changes: []store.Change{msg.change}}
	m.preview.load(m.repo)
}

var hostedMethods = []struct{ method, label, description string }{
	{"merge", "Merge commit", "Keep the individual commits and add a merge commit."},
	{"squash", "Squash", "Combine the changes into one commit."},
	{"rebase", "Rebase", "Replay each commit on the target branch."},
}

func (r *reviewEditor) mergeView(width, limit int) string {
	g := r.links[r.cursor].GitHub
	title := fmt.Sprintf("Merge %s #%d into %s?", r.project, g.Number, g.Base)
	if r.message != "" {
		title = r.message
	}
	selected := hostedMethods[r.choice]
	note := "Run project checks, then merge on GitHub."
	if r.skipChecks {
		note = "Merge on GitHub without running project checks."
	}
	// Keep the selected method visible even on the last page of a
	// long confirmation. Arrows choose a method, never a different PR.
	choice := pendStyle.Render(trunc("> "+selected.label, width))
	if limit <= 1 {
		return choice
	}
	text := []string{
		title, note, selected.description,
		"Source · " + g.Head + " " + shortHash(g.HeadCommit),
		"Target · " + g.Base + " " + shortHash(g.BaseCommit),
		"GitHub checks your permissions and the project's merge rules.",
	}
	text = append(text, "Other methods")
	for _, opt := range hostedMethods {
		if opt.method != selected.method {
			text = append(text, opt.label+" · "+opt.description)
		}
	}
	return choice + "\n" + r.reading.view(width, limit-1, text)
}

func (r *reviewEditor) confirmView(width, limit int) string {
	if r.confirm == "keep" {
		p := r.publication()
		title := "Set this revision aside?"
		if r.message != "" {
			title = r.message
		}
		return r.reading.view(width, limit, []string{title, "The local attempt stays in task history. GitHub will not change.", p.URL,
			"Resume tracking the published version " + shortHash(p.PublishedCommit) + "."})
	}
	if r.confirm == "merge" {
		return r.mergeView(width, limit)
	}
	g := r.links[r.cursor].GitHub
	title := fmt.Sprintf("Trust outside edits to %s #%d?", r.project, g.Number)
	note := "Project checks can run code on this computer. Only trust known edits."
	if r.skipChecks {
		note = "This task skips assistant review and project checks. Only continue if you trust these files."
	}
	if r.message != "" {
		title = r.message
	}
	return r.reading.view(width, limit, []string{title, note, g.Head + " → " + g.Base, g.HeadCommit, "No changes will be sent to GitHub."})
}

func (m Model) confirmReviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	r := m.reviews
	r.reading.move(msg.String(), r.confirm != "merge")
	if r.confirm == "merge" {
		switch msg.String() {
		case "up", "k":
			r.reading.offset = 0
			r.choice = (r.choice + len(hostedMethods) - 1) % len(hostedMethods)
		case "down", "j", "tab":
			r.reading.offset = 0
			r.choice = (r.choice + 1) % len(hostedMethods)
		}
	}
	if msg.String() != "enter" {
		return m, nil
	}
	link := r.links[r.cursor]
	st, err := store.Open(m.repo)
	if err == nil {
		switch r.confirm {
		case "keep":
			err = st.SetAsideRevision(r.publication())
		case "merge":
			err = st.RequestHostedMerge(r.task, link, link.GitHub.BaseCommit, link.GitHub.HeadCommit, hostedMethods[r.choice].method)
		case "recheck":
			err = st.RequestRecheck(r.task, link, link.GitHub.HeadCommit)
		default:
			err = store.ErrPublicationChanged
		}
		st.Close()
	}
	if err != nil {
		r.reading.offset = 0
		r.message = err.Error()
		return m, nil
	}
	m.reviews = nil
	m.reload()
	m.flash = "Queued the selected edits for review and checks"
	if r.skipChecks {
		m.flash = "Trusting the selected edits with project checks skipped"
	}
	if r.confirm == "merge" {
		m.flash = "Queued GitHub merge · " + hostedMethods[r.choice].label
	}
	if r.confirm == "keep" {
		m.flash = "Revision set aside. Tracking the GitHub pull request again."
	}
	return m, nil
}
