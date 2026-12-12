package tui

import "strings"

// panel keeps the active row visible when a resize leaves little space.
// The final line is reserved for the most important keyboard hints.
func panel(width, height int, heading, footer []string, body func(int) []string) string {
	w, h := max(1, width), max(1, height)
	top := min(len(heading), max(0, h-1))
	bottom := min(len(footer), max(0, h-top-1))
	if h >= 3 && bottom == 0 && len(footer) > 0 {
		top--
		bottom++
	}
	if h >= 5 && len(footer) > 1 && bottom < 2 && top > 1 {
		top--
		bottom++
	}
	limit := h - top - bottom
	lines := make([]string, 0, h)
	lines = append(lines, heading[:top]...)
	content := body(limit)
	lines = append(lines, content[:min(len(content), limit)]...)
	for len(lines) < h-bottom {
		lines = append(lines, "")
	}
	lines = append(lines, footer[len(footer)-bottom:]...)
	for i := range lines {
		lines[i] = trunc(lines[i], w)
	}
	return strings.Join(lines, "\n")
}
