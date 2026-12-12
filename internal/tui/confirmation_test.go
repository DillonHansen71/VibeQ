package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestShortcutVisibilityDuringResize(t *testing.T) {
	for _, text := range []string{
		"Enter trust edits without checks · ↑↓ read · Esc cancel",
		"Enter open · Tab inbox · o overlaps · ↑↓ move · Esc back",
		"m approve merge · e revise · v review · d changes · p PRs · o output · Esc inbox",
		"↑↓ method · Enter queue GitHub merge · PgUp/PgDn read · Esc cancel",
		"Enter confirm · Esc cancel · ↑↓ scroll",
	} {
		keys := strings.Split(text, " · ")
		for w := 3; w < 100; w++ {
			one := shortcutHint(text, w)
			top, bottom := detailHints(text, w)
			if !strings.Contains(one, "Esc") || !strings.Contains(bottom, "Esc") {
				t.Fatal(w, one, top, bottom)
			}
			for _, line := range []string{one, top, bottom} {
				if ansi.StringWidth(line) > w {
					t.Fatal(w, line)
				}
				for _, part := range strings.Split(line, " · ") {
					if part != "" && part != "Esc" && !slices.Contains(keys, part) {
						t.Fatalf("partial instruction at %d: %q in %q", w, part, line)
					}
				}
			}
		}
	}
}

func TestConfirmLongDestinationCanReadEveryLine(t *testing.T) {
	line := "release/" + strings.Repeat("weekly-", 30) + "通知"
	items := []string{"Open a pull request?", line, "Review before sending", strings.Repeat("fe01", 10), "End of review"}
	for _, sz := range [][2]int{{17, 2}, {24, 4}, {32, 5}, {62, 7}, {80, 24}} {
		var c confirmation
		w, h := sz[0], sz[1]
		var content string
		for i := 0; i < 100; i++ {
			page := ansi.Strip(c.view(w, h, items))
			rows := strings.Split(page, "\n")
			if len(rows) > h {
				t.Fatal(sz, page)
			}
			for _, row := range rows {
				if ansi.StringWidth(row) > w {
					t.Fatal(sz, row)
				}
			}
			content += rows[0]
			if strings.Contains(page, "End of review") {
				for _, row := range rows[1:] {
					if !strings.HasPrefix(row, "PgUp/PgDn") {
						content += row
					}
				}
				break
			}
			c.move("down", true)
		}
		if !strings.Contains(content, line) || !strings.Contains(content, items[3]) || !strings.Contains(content, "End of review") {
			t.Fatal(sz, content)
		}
		c.move("home", false)
		if !strings.Contains(ansi.Strip(c.view(w, h, items)), "Open a pull") {
			t.Fatal(sz)
		}
		c.move("pgdown", false)
		c.move("pgup", false)
		if c.offset != 0 {
			t.Fatal(sz, c)
		}
	}
}
