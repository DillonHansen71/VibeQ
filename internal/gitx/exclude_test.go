package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalExclusionsProtectLinkedWorktreeAndExistingSettings(t *testing.T) {
	repo := t.TempDir()
	call := func(dir string, args ...string) string {
		t.Helper()
		result, err := run(git(dir, args...))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	call(repo, "init", "-b", "main")
	call(repo, "commit", "--allow-empty", "-m", "start")
	initial := call(repo, "rev-parse", "HEAD")
	linked := filepath.Join(t.TempDir(), "linked")
	call(repo, "worktree", "add", "-b", "other", linked)
	path := filepath.Join(repo, ".git", "info", "exclude")
	original := "# keep .vibeq/ mentioned in comments\nlocal.notes"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{".vibeq/", "/.grok/config.toml", ".vibeq/", "/.grok/config.toml"} {
		if err := ExcludeLocally(linked, rule); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != original+"\n.vibeq/\n/.grok/config.toml\n" {
		t.Fatal(string(raw), err)
	}
	if err := os.MkdirAll(filepath.Join(linked, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(linked, ".grok", "config.toml")
	if err := os.WriteFile(local, []byte("mine\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := call(linked, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".grok"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".grok", "config.toml"), []byte("theirs\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call(repo, "add", "-f", ".grok/config.toml")
	call(repo, "commit", "-m", "new shared settings")
	incoming := call(repo, "rev-parse", "HEAD")
	if err := LandBranch(repo, "other", incoming, initial); err == nil || !strings.Contains(err.Error(), "overwrite a local path") {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(local); err != nil || string(got) != "mine\n" {
		t.Fatal("lost local settings")
	}
	if got := call(linked, "rev-parse", "HEAD"); got != initial {
		t.Fatal("target advanced")
	}
}
