package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

type preview struct {
	changes       []store.Change
	index, scroll int
	patch         string
	file          string
}

func (m *Model) openPreview() {
	if in, ok := m.question(); ok && in.Conflict != nil {
		m.preview = &preview{changes: in.Conflict.Changes(in.SubtaskID)}
		m.preview.load(m.repo)
		return
	}
	if len(m.changes) == 0 {
		m.flash = "No changes to preview yet"
		return
	}
	p := &preview{changes: m.changes}
	child := m.childID
	if in, ok := m.question(); ok {
		child = in.SubtaskID
	}
	for i, c := range p.changes {
		if c.ChildID == child {
			p.index = i
			break
		}
	}
	m.preview = p
	p.load(m.repo)
}

func (p *preview) load(repo string) {
	c := p.changes[p.index]
	var patch string
	var err error
	if p.file != "" {
		patch, err = gitx.FilePreview(repo, c.Base, c.Commit, p.file)
	} else {
		patch, err = gitx.ChangePreview(repo, c.Base, c.Commit)
	}
	p.scroll = 0
	p.patch = outputText(patch)
	if err != nil {
		p.patch = "Could not load this change. The saved revision may be unavailable."
	} else if p.patch == "" {
		p.patch = "No file changes."
	}
}

func (p *preview) closeOnKey(repo, key string, height int) bool {
	switch key {
	case "esc", "d", "q":
		return true
	case "tab", "shift+tab":
		dir := 1
		if key == "shift+tab" {
			dir = -1
		}
		p.index = (p.index + dir + len(p.changes)) % len(p.changes)
		p.load(repo)
	case "down", "j":
		p.scroll++
	case "up", "k":
		p.scroll = max(0, p.scroll-1)
	case "pgdown":
		p.scroll += max(1, height-7)
	case "pgup":
		p.scroll = max(0, p.scroll-max(1, height-7))
	case "home":
		p.scroll = 0
	case "end":
		p.scroll = len(p.patch)
	}
	return false
}

func (p *preview) view(width, limit int) string {
	c := p.changes[p.index]
	name := "Changes"
	if c.Label != "" {
		name += " · " + oneLine(outputText(c.Label))
	}
	if len(p.changes) > 1 {
		name += fmt.Sprintf(" · %d of %d", p.index+1, len(p.changes))
	}
	title := titleStyle.Render(trunc(name+" · "+shortHash(c.Commit), width))
	if limit <= 1 {
		return title
	}
	lines := strings.Split(ansi.Hardwrap(p.patch, width, true), "\n")
	p.scroll = min(p.scroll, max(0, len(lines)-limit+1))
	visible := lines[p.scroll:min(len(lines), p.scroll+limit-1)]
	for i, line := range visible {
		switch {
		case strings.HasPrefix(line, "diff --git"), strings.HasPrefix(line, "@@"):
			visible[i] = pendStyle.Render(line)
		case strings.HasPrefix(line, "+"):
			visible[i] = okStyle.Render(line)
		case strings.HasPrefix(line, "-"):
			visible[i] = badStyle.Render(line)
		}
	}
	return title + "\n" + strings.Join(visible, "\n")
}
