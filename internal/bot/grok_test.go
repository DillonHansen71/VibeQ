package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegisterOnlyThisProjectsVibeQEntry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := fixture(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for name, data := range map[string]string{
		"vibeq": "#!/bin/sh\nexit 1\n",
		"grok": `#!/bin/sh
set -eu
case "$*" in
 "mcp list --json")
  if test -e entries; then cat entries; else echo '[]'; fi ;;
 "mcp add --scope project vibeq -- vibeq mcp --profile grok-build")
  test ! -e entries
  echo '[{"name":"vibeq","scope":"project","command":"vibeq","args":["mcp","--profile","grok-build"]}]' > entries ;;
 "mcp list-tools vibeq")
   if test -e tools; then cat tools; else
     echo 'vibeq_project vibeq_list vibeq_task vibeq_events vibeq_submit vibeq_start vibeq_submit_batch vibeq_start_batch vibeq_reply vibeq_propose_fix'
   fi ;;
 "mcp remove --scope project vibeq") rm entries ;;
 *) exit 1 ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	call := func(action Registration, want string, shouldFail bool) {
		t.Helper()
		msg, err := ConfigureGrokBuild(t.Context(), repo, action)
		if err != nil {
			msg = err.Error()
		}
		if (err != nil) != shouldFail || !strings.Contains(msg, want) {
			t.Fatal(action, msg, err)
		}
	}
	call(Install, "enable", true)
	p, err := ReadProfile(repo, GrokBuild)
	if err != nil {
		t.Fatal(err)
	}
	p.Enabled, p.Branch = true, "main"
	p, _, err = SaveProfile(repo, p, false)
	if err != nil {
		t.Fatal(err)
	}
	call(Install, "Registered", false)
	call(Install, "Already registered", false)
	call(Check, "found", false)
	for _, names := range []string{
		"vibeq_task",
		"vibeq_task_backup",
		"vibeq_project vibeq_list vibeq_task vibeq_events vibeq_submit vibeq_start vibeq_submit_batch vibeq_start_batch vibeq_reply vibeq_propose_fix vibeq_merge",
	} {
		if err := os.WriteFile(filepath.Join(repo, "tools"), []byte(names), 0600); err != nil {
			t.Fatal(err)
		}
		call(Check, "different tools", true)
	}
	p.Allow = nil
	p, _, err = SaveProfile(repo, p, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tools"), []byte("Tools for vibeq (4):\n- vibeq_events (task_id, after)\n- vibeq_project ()\n- vibeq_list (batch_id, view)\n- vibeq_task (task_id)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call(Check, "found", false)
	p.Enabled = false
	if _, _, err = SaveProfile(repo, p, false); err != nil {
		t.Fatal(err)
	}
	call(Remove, "Removed", false)
	call(Remove, "No managed", false)
	p, err = ReadProfile(repo, GrokBuild)
	if err != nil {
		t.Fatal(err)
	}
	p.Enabled = true
	if _, _, err = SaveProfile(repo, p, false); err != nil {
		t.Fatal(err)
	}
	for _, conflict := range []string{
		`[{"name":"vibeq","scope":"user","command":"vibeq","args":["mcp","--profile","grok-build"]}]`,
		`[{"name":"vibeq","scope":"project","command":"custom"}]`,
		`[{"name":"vibeq","scope":"project","command":"vibeq","args":["mcp","--profile","local"]}]`,
	} {
		file := filepath.Join(repo, "entries")
		if err := os.WriteFile(file, []byte(conflict), 0600); err != nil {
			t.Fatal(err)
		}
		for _, action := range []Registration{Install, Check, Remove} {
			call(action, "left alone", true)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != conflict {
			t.Fatal("overwrote an existing server")
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, ".grok")); err != nil {
		t.Fatal(err)
	}
	call(Remove, "check this project", true)
}

func TestRegistrationCannotHideExistingSettings(t *testing.T) {
	repo := fixture(t)
	if !CanRegisterLocally(repo) {
		t.Fatal("new file not offered")
	}
	path := filepath.Join(repo, ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if CanRegisterLocally(repo) {
		t.Fatal("hid untracked file")
	}
	vcs(t, repo, "add", "-f", ".grok/config.toml")
	vcs(t, repo, "commit", "-m", "existing file")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if CanRegisterLocally(repo) {
		t.Fatal("hid missing tracked file")
	}
	vcs(t, repo, "add", ".grok/config.toml")
	if CanRegisterLocally(repo) {
		t.Fatal("hid staged deletion")
	}
}
