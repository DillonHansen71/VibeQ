package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A confirmation has its own reading position. It can be shorter than
// the underlying task view, especially after the terminal is resized.
type confirmation struct {
	offset, step int
}

// Merge method selection uses the arrow keys. Paging, Home and End
// always move through the explanation without changing the selection.
func (c *confirmation) move(key string, arrows bool) {
	switch key {
	case "home":
		c.offset = 0
	case "end":
		c.offset = 1 << 30
	case "pgup":
		c.offset = max(0, c.offset-max(1, c.step))
	case "pgdown":
		c.offset += max(1, c.step)
	case "up", "k":
		if arrows {
			c.offset = max(0, c.offset-1)
		}
	case "down", "j":
		if arrows {
			c.offset++
		}
	}
}

func (c *confirmation) view(width, limit int, text []string) string {
	if limit <= 0 {
		return ""
	}
	w := max(1, width)
	var lines []string
	for i, part := range text {
		wrapped := ansi.Hardwrap(ansi.Wordwrap(outputText(part), w, ""), w, true)
		for _, line := range strings.Split(wrapped, "\n") {
			if i == 0 {
				line = titleStyle.Render(line)
			}
			lines = append(lines, line)
		}
	}
	if c == nil {
		c = &confirmation{}
	}
	c.step = max(1, limit-1)
	count := limit
	paging := len(lines) > limit && limit >= 4 && w >= 24
	if paging {
		count--
	}
	c.offset = min(c.offset, max(0, len(lines)-count))
	end := min(len(lines), c.offset+count)
	body := strings.Join(lines[c.offset:end], "\n")
	if paging {
		body += "\n" + mutedStyle.Render(trunc(fmt.Sprintf("PgUp/PgDn · %d–%d/%d", c.offset+1, end, len(lines)), w))
	}
	return body
}
