package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/store"
)

func TestActivityMeterReflectsWorkWithoutShiftingText(t *testing.T) {
	m := Model{motion: true}
	m.snap.Tasks = []store.Task{{Parent: store.Parent{Status: "running"}}}
	before := masthead("sample · main", 80, true, m.frame)
	m.advanceMeter()
	after := masthead("sample · main", 80, true, m.frame)
	if before == after || strings.Replace(before, meterFrames[0], meterFrames[1], 1) != after {
		t.Fatalf("unexpected animation frame:\n%s\n%s", before, after)
	}
	m.snap.Tasks[0].NeedsInput = true
	m.advanceMeter()
	if m.frame != 0 {
		t.Fatal("meter moved while waiting for input")
	}
	m.snap.Tasks[0].NeedsInput = false
	m.snap.Tasks[0].Subtasks = []store.Subtask{{Status: "merge_pending"}}
	m.advanceMeter()
	if m.frame != 0 {
		t.Fatal("meter moved while waiting for a merge")
	}
	m.snap.Tasks[0].Subtasks[0].Status = "running"
	m.advanceMeter()
	if m.frame != 1 {
		t.Fatal("working child did not move meter")
	}
	m.applySlash("/motion")
	m.advanceMeter()
	if m.frame != 0 || m.motion {
		t.Fatal("motion toggle did not stop the meter")
	}
	m.applySlash("/motion")
	m.detail = true
	m.advanceMeter()
	if m.frame != 0 {
		t.Fatal("meter moved while reading details")
	}
}

func TestMastheadFitsNarrowTerminals(t *testing.T) {
	for width := 1; width <= 80; width++ {
		header := masthead(strings.Repeat("界", 40), width, width >= 58, 0)
		for _, line := range strings.Split(header, "\n") {
			if n := ansi.StringWidth(line); n > width {
				t.Fatalf("width %d, rendered %d: %s", width, n, line)
			}
		}
	}
	// Truncating colored content must close the style before the next row.
	out := trunc("\x1b[31m界abcdef\x1b[0m", 4)
	if !strings.HasSuffix(out, "\x1b[0m") || ansi.StringWidth(out) > 4 {
		t.Fatalf("unsafe color truncation: %q", out)
	}
}
