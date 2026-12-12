package bot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"vibeq/internal/gitx"
)

type Registration string

const (
	Install      Registration = "install"
	InstallLocal Registration = "install-local"
	Remove       Registration = "remove"
	Check        Registration = "check"
)

const grokFile = ".grok/config.toml"

var grokToolName = regexp.MustCompile(`\bvibeq_[a-zA-Z0-9_]+\b`)

// Compare the installed command's visible tools with the same registration
// code used by the saved profile. A single working read tool is not enough
// to verify that delegation or restrictions took effect.
func verifyGrokTools(repo string, p Profile, text []byte) error {
	s, err := OpenProfile(repo, p)
	if err != nil {
		return err
	}
	defer s.Close()
	got := grokToolName.FindAllString(string(text), -1)
	slices.Sort(got)
	slices.Sort(s.toolNames)
	if !slices.Equal(slices.Compact(got), s.toolNames) {
		return errors.New("Grok Build found different tools than this connection allows. Check your VibeQ installation, reopen Grok Build and verify again")
	}
	return nil
}

// Only offer to exclude a brand new settings file. In particular, never
// hide an existing config, staged deletion or missing tracked file.
func CanRegisterLocally(repo string) bool {
	if _, err := os.Lstat(filepath.Join(repo, grokFile)); !os.IsNotExist(err) {
		return false
	}
	for _, args := range [][]string{{"ls-files", "--cached"}, {"ls-tree", "HEAD"}} {
		b, err := exec.Command("git", "-C", repo, args[0], args[1], "--", grokFile).Output()
		if err != nil || len(b) != 0 {
			return false
		}
	}
	return true
}

// ConfigureGrokBuild is invoked only from a confirmed local TUI action.
// A profile never contains an executable path, command arguments or
// credentials. The MCP client uses VibeQ's fixed, project-relative entry.
func ConfigureGrokBuild(ctx context.Context, repo string, action Registration) (string, error) {
	if action != Install && action != InstallLocal && action != Remove && action != Check {
		return "", errors.New("choose an action in /bots")
	}
	var p Profile
	if action != Remove {
		var err error
		p, err = ReadProfile(repo, GrokBuild)
		if err != nil || !p.Enabled {
			return "", errors.New("enable Grok Build in /bots first")
		}
		if _, err := exec.LookPath("vibeq"); err != nil {
			return "", errors.New("install VibeQ on this computer so Grok Build can find it")
		}
	}
	for _, file := range []string{".grok", grokFile} {
		info, err := os.Lstat(filepath.Join(repo, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("check this project's .grok settings before continuing")
		}
	}
	grok, err := exec.LookPath("grok")
	if err != nil {
		return "", errors.New("install the Grok Build CLI first")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	call := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, grok, append([]string{"mcp"}, args...)...)
		cmd.Dir = repo
		cmd.WaitDelay = time.Second
		return cmd.Output()
	}
	list, err := call("list", "--json")
	var servers []struct {
		Name    string
		Scope   string
		Command string
		Args    []string
	}
	if err != nil || json.Unmarshal(list, &servers) != nil {
		return "", errors.New("Grok Build could not list its connections. Check your local installation")
	}
	args := []string{"mcp", "--profile", GrokBuild}
	installed := false
	for _, existing := range servers {
		if existing.Name != "vibeq" {
			continue
		}
		if existing.Scope != "project" || existing.Command != "vibeq" || !slices.Equal(existing.Args, args) {
			return "", errors.New("Grok Build already has a different connection named vibeq. Its settings were left alone")
		}
		installed = true
	}
	switch action {
	case Install, InstallLocal:
		if installed {
			return "Already registered in this project.", nil
		}
		if action == InstallLocal && !CanRegisterLocally(repo) {
			return "", errors.New("the project's Grok Build settings changed. Review this connection again")
		}
		if _, err := call(append([]string{"add", "--scope", "project", "vibeq", "--", "vibeq"}, args...)...); err != nil {
			return "", errors.New("Grok Build could not add this project connection")
		}
		if action == InstallLocal {
			info, err := os.Lstat(filepath.Join(repo, grokFile))
			if err != nil || !info.Mode().IsRegular() {
				return "", errors.New("Grok Build did not create the expected settings file. Check its configuration")
			}
			if gitx.ExcludeLocally(repo, "/"+grokFile) != nil ||
				exec.CommandContext(ctx, "git", "-C", repo, "check-ignore", "--quiet", "--", grokFile).Run() != nil {
				return "", errors.New("registered, but the settings file still needs attention. Review .grok/config.toml before sharing changes")
			}
			return "Registered. Kept the new settings file local. Reopen this project in Grok Build.", nil
		}
		return "Registered. Reopen this project in Grok Build.", nil
	case Remove:
		if !installed {
			return "No managed Grok Build entry in this project.", nil
		}
		if _, err := call("remove", "--scope", "project", "vibeq"); err != nil {
			return "", errors.New("Grok Build could not remove this project connection")
		}
		return "Removed the Grok Build entry from this project.", nil
	default:
		if !installed {
			return "", errors.New("register this project in Grok Build first")
		}
		text, err := call("list-tools", "vibeq")
		if err != nil || !strings.Contains(string(text), "vibeq_task") {
			return "", errors.New("Grok Build could not open VibeQ. Review the project's trust settings in Grok Build and check the installation")
		}
		if err := verifyGrokTools(repo, p, text); err != nil {
			return "", err
		}
		return "Grok Build found VibeQ's task tools.", nil
	}
}
