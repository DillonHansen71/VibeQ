package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vibeq/internal/gitx"
	"vibeq/internal/paths"
)

// Config is the project configuration snapshotted onto each task at submit time.
type Config struct {
	Assignment string            `json:"assignment,omitempty"` // One-time routing choice in the submitted snapshot.
	Harnesses  []string          `json:"harnesses,omitempty"`
	Prompts    map[string]string `json:"prompts,omitempty"`
	Team       Team              `json:"team,omitempty"`
	QueueSettings
	Profile        Profile          `json:"profile"`
	Profiles       []Profile        `json:"profiles,omitempty"`
	Phases         map[string]Phase `json:"phases"`
	Commands       Commands         `json:"commands"`
	Discovered     []string         `json:"discovered_harnesses,omitempty"`
	RetryLimit     int              `json:"retry_limit"`
	ConflictPolicy string           `json:"conflict_policy"`
	Remote         Remote           `json:"remote,omitempty"`
}

// Remote is opt-in delivery. An empty URL leaves every remote action off.
type Remote struct {
	URL      string `json:"url,omitempty"`
	Base     string `json:"base,omitempty"`
	Push     bool   `json:"push,omitempty"`
	PR       bool   `json:"pr,omitempty"`
	Upstream bool   `json:"upstream,omitempty"`
}

type Profile struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Harness     string   `json:"harness"`
	Model       string   `json:"model"`
	Effort      string   `json:"effort"`
	Work        []string `json:"work,omitempty"`
}

type Phase struct {
	Harness string `json:"harness"`
}

type Commands struct {
	Plan       []string `json:"plan,omitempty"`
	Work       []string `json:"work"`
	Review     []string `json:"review"`
	Acceptance []string `json:"acceptance"`
	Route      []string `json:"route,omitempty"`
	Rework     []string `json:"rework,omitempty"`
}

// FormattingCheck is the minimum check in a guided project.
const FormattingCheck = `git diff --check "$VIBEQ_BASE" "$VIBEQ_COMMIT"`

// Placeholder identifies the no-op commands in older default settings.
func Placeholder(cmd []string) bool {
	if len(cmd) == 1 {
		return cmd[0] == "true" || cmd[0] == "/bin/true" || cmd[0] == "/usr/bin/true"
	}
	if len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" {
		switch strings.TrimSpace(cmd[2]) {
		case "true", ":", "exit 0":
			return true
		}
	}
	return false
}

func Default() Config {
	return Config{
		QueueSettings: DefaultQueue(),
		Profile: Profile{
			Name:        "default",
			Description: "General changes",
			Harness:     "command",
			Model:       "",
			Effort:      "",
		},
		Phases: map[string]Phase{
			"planning":     {Harness: "command"},
			"work":         {Harness: "command"},
			"verification": {Harness: "command"},
			"rework":       {Harness: "command"},
		},
		Commands: Commands{
			Work:       []string{"sh", "-c", "printf '%s\\n' \"$VIBEQ_PROMPT\" > .vibeq-change.md"},
			Review:     []string{"true"},
			Acceptance: []string{"true"},
		},
		RetryLimit:     1,
		ConflictPolicy: "needs_input",
	}
}

// Load reads .vibeq/config.json, creating the default file on first use.
// Discovered harnesses are refreshed in memory and are not written back over
// a config the user already edited.
func Load(repo string) (Config, error) {
	if err := os.MkdirAll(paths.Dir(repo), 0o755); err != nil {
		return Config{}, err
	}
	cfg := Default()
	b, err := os.ReadFile(paths.Config(repo))
	if errors.Is(err, os.ErrNotExist) {
		if err := writeSettings(paths.Config(repo), []byte("{}\n"), true); err != nil && !errors.Is(err, os.ErrExist) {
			return Config{}, err
		}
		b, err = os.ReadFile(paths.Config(repo))
	}
	if err != nil {
		return Config{}, err
	}
	// Guided projects have a basic Git check even without a project test
	// command. Explicit acceptance commands still win during decoding.
	var settings struct{ Team *Team }
	if err := json.Unmarshal(b, &settings); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if settings.Team != nil {
		cfg.Commands.Acceptance = []string{"sh", "-c", FormattingCheck}
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if cfg.ParallelTasks < 1 {
		return Config{}, fmt.Errorf("parallel_tasks must be at least 1")
	}
	if err := cfg.AssistantLimits.validate(); err != nil {
		return Config{}, err
	}
	if cfg.RetryLimit < 0 {
		cfg.RetryLimit = 0
	}
	if cfg.ConflictPolicy == "" {
		cfg.ConflictPolicy = "needs_input"
	}
	cfg.Discovered = Discover()
	return cfg, nil
}

func Save(repo string, cfg Config) error {
	if err := os.MkdirAll(paths.Dir(repo), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeSettings(paths.Config(repo), b, false)
}

// Publish a complete file so a concurrent submit always sees valid settings.
// Initializers use an exclusive link so they cannot replace a saved setup.
func writeSettings(path string, data []byte, createOnly bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if info, statErr := os.Stat(path); statErr == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if createOnly {
		return os.Link(f.Name(), path)
	}
	return os.Rename(f.Name(), path)
}

func Parse(raw string) (Config, error) {
	cfg := Default()
	// Snapshots written before automatic landing required explicit approval.
	cfg.AutoMerge = false
	if strings.TrimSpace(raw) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Ensure prepares .vibeq directories, config, an empty hooks dir, and a
// git exclude entry so worktrees do not show up as untracked files.
func Ensure(repo string) error {
	top, err := gitTop(repo)
	if err != nil {
		return err
	}
	if err := EnsureStorage(top); err != nil {
		return err
	}
	_, err = Load(top)
	return err
}

// EnsureStorage prepares local state for a known repository root.
// Reading a saved request receipt does not require current settings.
func EnsureStorage(top string) error {
	if err := os.MkdirAll(paths.Worktrees(top), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(paths.Hooks(top), 0o755); err != nil {
		return err
	}
	return gitx.ExcludeLocally(top, ".vibeq/")
}

func Discover() []string {
	names := []string{"codex", "claude", "grok", "opencode", "aider", "cursor-agent", "agent"}
	seen := map[string]bool{}
	var found []string
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			resolved, err := filepath.EvalSymlinks(path)
			if err == nil {
				if seen[resolved] {
					continue
				}
				seen[resolved] = true
			}
			found = append(found, name)
		}
	}
	return found
}

func gitTop(repo string) (string, error) {
	cmd := exec.Command("git", "-C", repo, "rev-parse", "--show-toplevel")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
