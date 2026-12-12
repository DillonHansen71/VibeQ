package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/cli"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func TestOverlapsByBranchAndRequestedCard(t *testing.T) {
	repo := initRepo(t)
	base := git(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "notes\n\tfile"), []byte("private text"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "--", "notes\n\tfile")
	git(t, repo, "commit", "-m", "save")
	head := git(t, repo, "rev-parse", "HEAD")
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, p := range []store.Parent{
		{ID: "a", Prompt: "One\x1b[2J", TargetBranch: "main"},
		{ID: "b", Prompt: "Two", TargetBranch: "main"},
		{ID: "c", Prompt: "Three", TargetBranch: "main"},
		{ID: "d", Prompt: "Four", TargetBranch: "release"},
		{ID: "e", Prompt: "Five", TargetBranch: "release"},
		{ID: "f", Prompt: "Done", TargetBranch: "main", Status: "complete"},
		{ID: "g", Prompt: "Private branch", TargetBranch: "develop"},
		{ID: "h", Prompt: "Missing", TargetBranch: "main", CandidateCommit: strings.Repeat("f", 40)},
	} {
		if p.CandidateCommit == "" {
			p.CandidateCommit = head
		}
		if p.Status == "" {
			p.Status = "merge_pending"
		}
		p.BaseCommit = base
		if err := st.InsertParent(p); err != nil {
			t.Fatal(err)
		}
	}
	read := func(args ...string) engine.OverlapReport {
		t.Helper()
		var r engine.OverlapReport
		out := commandOutput(t, repo, append([]string{"overlaps", "--json"}, args...)...)
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(out, err)
		}
		return r
	}
	r := read()
	if len(r.Files) != 2 || r.Compared != 6 || r.Incomplete != 1 || r.Files[0].File != "notes\n\tfile" || len(r.Files[0].Edits) != 3 || r.Files[1].Branch != "release" {
		t.Fatalf("%+v", r)
	}
	r = read("d")
	if len(r.Files) != 1 || r.Files[0].Edits[1].TaskID != "e" {
		t.Fatalf("%+v", r)
	}
	if len(read("g").Files) != 0 {
		t.Fatal("included another branch")
	}
	text := commandOutput(t, repo, "overlaps")
	if !strings.Contains(text, `"notes\n\tfile"`) || strings.ContainsAny(text, "\x1b\t") || !strings.Contains(text, "Partial results") || strings.Contains(text, "private text") {
		t.Fatal(text)
	}
	if cli.Run([]string{"--repo", repo, "overlaps", "unknown"}) == 0 {
		t.Fatal("accepted unknown id")
	}
	if git(t, repo, "rev-parse", "HEAD") != head || git(t, repo, "status", "--porcelain") != "" {
		t.Fatal("inspection changed the project")
	}
}

func TestFirstUseReportsKeepLocalDataOutOfGit(t *testing.T) {
	for _, command := range []string{"overlaps", "queue", "recap", "inbox", "history", "events"} {
		t.Run(command, func(t *testing.T) {
			repo := initRepo(t)
			commandOutput(t, repo, command, "--json")
			if got := git(t, repo, "status", "--porcelain"); got != "" {
				t.Fatalf("created visible state: %s", got)
			}
		})
	}
}
