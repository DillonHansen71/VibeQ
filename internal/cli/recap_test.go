package cli_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"vibeq/internal/cli"
	"vibeq/internal/store"
)

func TestCommandReadsAndAcknowledgesOneRecap(t *testing.T) {
	repo := initRepo(t)
	cmd := func(args ...string) string { return commandOutput(t, repo, args...) }
	id := cmd("submit", "--backlog", "Save for later")
	var recap store.Recap
	if err := json.Unmarshal([]byte(cmd("recap", "--json")), &recap); err != nil {
		t.Fatal(err)
	}
	if len(recap.Updates) != 1 || recap.Updates[0].ID != id {
		t.Fatal(recap)
	}
	cursor := strconv.FormatInt(recap.Cursor, 10)
	if got := cmd("recap"); !strings.Contains(got, "Save for later") || !strings.Contains(got, "--mark-seen "+cursor) {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"--mark-seen", "-1"}, {"--after", "-1"}, {"--after", "0", "--mark-seen", cursor}, {"--mark-seen", cursor + "0"}, {"unexpected"}} {
		if cli.Run(append([]string{"--repo", repo, "recap"}, args...)) == 0 {
			t.Fatal("accepted", args)
		}
	}
	cmd("recap", "--mark-seen", cursor)
	if got := cmd("recap"); !strings.Contains(got, "No new activity") {
		t.Fatal(got)
	}
	if got := cmd("recap", "--after", "0"); !strings.Contains(got, id) {
		t.Fatal(got)
	}
}
