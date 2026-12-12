package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

type reviewEditor struct {
	task         string
	target       string
	project      string
	skipChecks   bool
	publications []store.Publication
	confirm      string
	reading      confirmation
	loadingDelta bool
	links        []store.ReviewLink
	cursor       int
	editing      bool
	choice       int
	adding       bool
	viewing      bool
	revising     bool
	comment      int
	draft        string
	scroll       int
	url          textinput.Model
	message      string
}

func (m *Model) editReviews() {
	if t := m.selected(); t != nil {
		m.reviews = &reviewEditor{task: t.ID, links: t.Reviews, target: t.TargetBranch, project: t.Project,
			publications: t.Publications, skipChecks: t.Mode == config.VibeMax}
		link := m.history.selectedLink()
		if m.inbox.open {
			link = m.inbox.selected().ReviewURL
		}
		if link != "" {
			for i, pr := range t.Reviews {
				if pr.URL == link {
					m.reviews.cursor = i
					break
				}
			}
		}
		m.flash = ""
	}
}

var reviewChoices = []string{"Open", "Changes requested", "Approved", "Merged", "Closed", "Remove local link"}

func (m Model) reviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	r := m.reviews
	key := msg.String()
	if key == "esc" {
		if r.confirm != "" {
			r.confirm, r.message = "", ""
			r.reading = confirmation{}
		} else if r.revising {
			r.revising = false
			r.message = ""
		} else if r.adding || r.editing {
			r.adding, r.editing = false, false
			r.message = ""
		} else if r.viewing {
			r.viewing = false
		} else {
			m.reviews = nil
		}
		return m, nil
	}
	if r.confirm != "" {
		return m.confirmReviewKey(msg)
	}
	if r.revising {
		return m.revisionKey(msg)
	}
	if r.adding && key != "enter" {
		var cmd tea.Cmd
		r.url, cmd = r.url.Update(msg)
		return m, cmd
	}
	if !r.adding && !r.editing && r.cursor < len(r.links) && (key == "g" || key == "ctrl+g") {
		cmd := m.fetchReview(r.task, r.links[r.cursor].URL)
		return m, cmd
	}
	if r.viewing {
		switch key {
		case "d":
			if r.canRecheck() && !r.loadingDelta {
				return m, m.fetchDelta()
			}
		case "r":
			if r.canRecheck() {
				r.confirm = "recheck"
				r.message = ""
			}
		case "m":
			if r.canMerge() {
				r.confirm = "merge"
				r.choice = 0
				r.message = ""
			} else if g := r.links[r.cursor].GitHub; g != nil && g.MergeBarrier() != "" {
				m.flash = g.MergeBarrier()
			}
		case "x":
			if r.publication().CanSetAside() {
				r.confirm = "keep"
				r.message = ""
			}
		case "e":
			if r.canRevise() {
				r.revising = true
				r.comment = -1
				r.draft = ""
				r.url = textinput.New()
				r.url.Width = max(1, m.width-10)
				r.url.Prompt = "Change> "
				r.url.Placeholder = "Describe a revision for your assistant"
				r.url.CharLimit = 4000
				cmd := r.url.Focus()
				return m, cmd
			}
		case "up", "k":
			r.scroll = max(0, r.scroll-1)
		case "down", "j":
			r.scroll++
		case "pgup":
			r.scroll = max(0, r.scroll-max(1, m.height-7))
		case "pgdown":
			r.scroll += max(1, m.height-7)
		case "home":
			r.scroll = 0
		case "end":
			r.scroll = 1 << 30
		}
		return m, nil
	}
	if key == "v" && !r.editing && r.cursor < len(r.links) {
		r.viewing = true
		r.scroll = 0
		return m, nil
	}
	cursor, n := &r.cursor, len(r.links)+1
	if r.editing {
		cursor, n = &r.choice, len(reviewChoices)
	}
	switch key {
	case "up", "k":
		*cursor = (*cursor + n - 1) % n
	case "down", "j":
		*cursor = (*cursor + 1) % n
	case "enter":
		if !r.adding && !r.editing {
			if r.cursor == len(r.links) {
				r.adding = true
				r.url = textinput.New()
				r.url.Prompt = "Link> "
				r.url.Width = max(1, m.width-8)
				r.url.CharLimit = 2048
				r.url.Placeholder = "Paste a pull request URL"
				cmd := r.url.Focus()
				return m, cmd
			}
			if r.links[r.cursor].ManagedID != "" {
				r.viewing = true
				r.scroll = 0
				return m, nil
			}
			r.editing = true
			r.choice = max(0, slices.Index(store.ReviewStates, r.links[r.cursor].State))
			return m, nil
		}
		st, err := store.Open(m.repo)
		if err == nil {
			defer st.Close()
			if r.adding {
				err = st.LinkReview(r.task, r.url.Value(), "")
			} else {
				state := "remove"
				if r.choice < len(store.ReviewStates) {
					state = store.ReviewStates[r.choice]
				}
				err = st.EditReview(r.task, r.links[r.cursor], state)
			}
		}
		if err != nil {
			r.message = err.Error()
			return m, nil
		}
		m.reviews = nil
		if m.history != nil {
			m.detail = false
			m.loadHistory()
		} else {
			m.reload()
		}
		m.flash = "Local PR links updated"
	}
	return m, nil
}

func (r *reviewEditor) view(width, limit int) string {
	if r.confirm != "" {
		return r.confirmView(width, limit)
	}
	if r.revising {
		if limit <= 1 {
			return trunc(r.url.View(), width)
		}
		pr := r.links[r.cursor].GitHub
		lines := []string{trunc(fmt.Sprintf("Ask for a revision · GitHub #%d · %s", pr.Number, pr.Title), width)}
		if limit > 2 {
			hint := "Only the instructions below will be sent. Review the result before publishing."
			if r.comment >= 0 {
				hint = fmt.Sprintf("Feedback %d of %d · Edit this suggestion before sending", r.comment+1, len(pr.Feedback))
			}
			lines = append(lines, mutedStyle.Render(trunc(hint, width)))
		}
		if r.message != "" {
			lines[0] = trunc(r.message, width)
		}
		return strings.Join(append(lines, trunc(r.url.View(), width)), "\n")
	}
	if r.viewing {
		return r.githubView(width, limit)
	}
	header := "Pull requests · Local reports and GitHub"
	if r.adding {
		header = "Add a link · No connection to the host is needed"
		if r.message != "" {
			header = r.message
		}
		if limit == 1 {
			return trunc(r.url.View(), width)
		}
		return trunc(header, width) + "\n" + trunc(r.url.View(), width)
	}
	var rows []string
	cursor := r.cursor
	if r.editing {
		header = r.links[r.cursor].URL
		cursor = r.choice
		rows = reviewChoices
	} else {
		for _, pr := range r.links {
			rows = append(rows, oneLine(outputText(pr.Label()+" · "+pr.URL)))
		}
		rows = append(rows, "Add a pull request…")
	}
	if r.message != "" {
		header = r.message
	}
	lines := []string{titleStyle.Render(trunc(header, width))}
	start := max(0, cursor-max(1, limit-1)+1)
	for i := start; i < min(len(rows), start+max(1, limit-1)); i++ {
		if i == cursor {
			lines = append(lines, selStyle.Render(fit("> "+rows[i], width)))
		} else {
			lines = append(lines, trunc("  "+rows[i], width))
		}
	}
	if limit == 1 {
		return lines[1]
	}
	return strings.Join(lines, "\n")
}

func (r *reviewEditor) publication() store.Publication {
	if r.cursor >= len(r.links) {
		return store.Publication{}
	}
	for _, p := range r.publications {
		if p.WorkID == r.links[r.cursor].ManagedID {
			return p
		}
	}
	return store.Publication{}
}

func (r *reviewEditor) canRevise() bool {
	return r.cursor < len(r.links) && r.publication().CanRevise(r.target, r.links[r.cursor])
}

func (r *reviewEditor) canRecheck() bool {
	return r.cursor < len(r.links) && r.publication().CanRecheck(r.target, r.links[r.cursor])
}

func (r *reviewEditor) canMerge() bool {
	return r.cursor < len(r.links) && r.publication().CanMergeHosted(r.target, r.links[r.cursor])
}

func (m Model) revisionKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	r := m.reviews
	link := r.links[r.cursor]
	switch msg.String() {
	case "tab", "shift+tab":
		comments := link.GitHub.Feedback
		if len(comments) == 0 {
			return m, nil
		}
		if r.comment < 0 {
			r.draft = r.url.Value()
		}
		dir := 1
		if msg.String() == "shift+tab" {
			dir = -1
		}
		n := len(comments) + 1
		r.comment = (r.comment+1+dir+n)%n - 1
		value := r.draft
		if r.comment >= 0 {
			c := comments[r.comment]
			value = c.Body
			if c.File != "" {
				value = c.File + " · " + value
			}
		}
		r.url.SetValue(value)
		r.url.CursorEnd()
	case "enter":
		st, err := store.Open(m.repo)
		if err == nil {
			err = st.RequestRevision(r.task, link, r.url.Value())
			st.Close()
		}
		if err != nil {
			r.message = err.Error()
			return m, nil
		}
		m.reviews = nil
		m.reload()
		m.flash = "Revision queued. Review the result in Needs me before publishing."
	default:
		r.message = ""
		var cmd tea.Cmd
		r.url, cmd = r.url.Update(msg)
		return m, cmd
	}
	return m, nil
}
