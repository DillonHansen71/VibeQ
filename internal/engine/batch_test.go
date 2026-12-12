package engine

import (
	"slices"
	"strings"
	"testing"

	"vibeq/internal/config"
)

func TestSplitRequestsKeepsLiteralDescriptions(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"\n Fresh search \r\n Faster export \r\n", []string{"Fresh search", "Faster export"}},
		{"  - [ ] Save the schedule\r\n    before closing.\n  * [ ] Make it easy to read\n    - On a phone\n    - On a tablet", []string{"Save the schedule\nbefore closing.", "Make it easy to read\n- On a phone\n- On a tablet"}},
		{"1. Fix the sidebar\n2) Update public notes\n• /quit\n+ $HOME", []string{"Fix the sidebar", "Update public notes", "/quit", "$HOME"}},
		{"a description\n  with an explanation\nanother request", []string{"a description\nwith an explanation", "another request"}},
		{"\r\n    \t ", nil},
	} {
		var actual []string
		for _, item := range SplitRequests(tc.input) {
			actual = append(actual, item.Description)
		}
		if !slices.Equal(actual, tc.want) {
			t.Fatalf("got %#v want %#v", actual, tc.want)
		}
	}
}

func TestPreviewSuggestsConfiguredRolesAndExplainsOverlap(t *testing.T) {
	cfg := config.Default()
	cfg.Team = config.Team{"general": {Assistant: "/private/bin/codex"}, "frontend": {Assistant: "claude"}}
	if err := cfg.ApplyTeam(); err != nil {
		t.Fatal(err)
	}
	b := Batch{Items: []BatchItem{
		{Description: "Make the navigation work on a phone"},
		{Description: "Save weekly email"},
		{Description: " Show weekly email in settings "},
		{Description: "Save   weekly EMAIL"},
		{Description: "Update navigation", Assignee: "auto"},
		{Description: "Update navigation", Assignee: "project", Success: "Use the existing colors."},
	}}
	b, err := b.normalized()
	if err != nil {
		t.Fatal(err)
	}
	target := target{request: b.Common, cfg: cfg, branch: "release"}
	p := target.suggest(b, map[string]string{"saved": "Save weekly email"})
	cards := p.Items
	if cards[0].Assignee != "frontend" || !strings.Contains(cards[0].By, "claude") || !strings.Contains(cards[0].Reason, "navigation") || cards[1].Assignee != "" || cards[1].By != "general · codex" {
		t.Fatal(cards)
	}
	if !slices.Contains(cards[1].Overlap, 3) || cards[3].Duplicate != 2 || cards[1].Existing != "saved" || cards[0].Duplicate != 0 || cards[4].Assignee != "auto" || cards[5].Assignee != "" || cards[5].Duplicate != 0 {
		t.Fatal(cards)
	}
	cfg.Commands.Route = []string{"project-route"}
	target.cfg = cfg
	if got := target.suggest(b, nil).Items[0]; got.Assignee != "" || got.By != "Project routing" {
		t.Fatal(got)
	}
}

func TestBatchRejectsImpossibleDependencies(t *testing.T) {
	for _, after := range [][]int{{0}, {2}, {3}, {-1}} {
		b := Batch{Items: []BatchItem{{Description: "One"}, {Description: "Two", After: after}}}
		if _, err := b.normalized(); err == nil {
			t.Fatal(after)
		}
	}
	b := Batch{Items: []BatchItem{{Description: "One"}, {Description: "Two", After: []int{1, 1}}}, Ordered: true}
	if got, err := b.normalized(); err != nil || !slices.Equal(got.Items[1].After, []int{1}) || len(b.Items[1].After) != 2 {
		t.Fatal(err, got)
	}
}
