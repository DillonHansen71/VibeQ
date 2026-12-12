package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"vibeq/internal/paths"
)

// Team is the user-facing setup. Omitted roles inherit general work, except
// repairs, which inherit the assistant that implemented the change.
type Team map[string]Assistant

type Assistant struct {
	Assistant string `json:"assistant"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
}

// NeedsSetup identifies the empty settings file created for a new project.
func NeedsSetup(repo string) bool {
	data, err := os.ReadFile(paths.Config(repo))
	if err != nil {
		return os.IsNotExist(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return false
	}
	// Project preferences can be saved before a person has chosen any
	// assistants. They do not turn the example command into a work profile.
	for _, key := range []string{"prompts", "parallel_tasks", "auto_merge", "conflict_policy", "assistant_limits"} {
		delete(fields, key)
	}
	return len(fields) == 0
}

func (team Team) Validate() error {
	if team["general"].Assistant == "" {
		return fmt.Errorf("choose an assistant for general work")
	}
	for role, a := range team {
		if !slices.Contains([]string{"general", "frontend", "planning", "review", "repair"}, role) {
			return fmt.Errorf("unknown assistant role %q", role)
		}
		if !ValidExecutable(a.Assistant) {
			return fmt.Errorf("enter the assistant executable for %s", role)
		}
	}
	return nil
}

func ValidExecutable(name string) bool {
	if filepath.IsAbs(name) {
		return !strings.ContainsAny(name, "\n\r\x00")
	}
	return name != "" && name != "." && name != ".." && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, "/ \t\n\r\x00")
}

func (team Team) For(role string) Assistant {
	if a, ok := team[role]; ok {
		return a
	}
	return team["general"]
}

// Worker returns the guided assignment for a work or repair command.
// Custom routed profiles continue to run their own commands.
func (team Team) Worker(profile string, repair bool) Assistant {
	if repair {
		if a, ok := team["repair"]; ok {
			return a
		}
	}
	switch profile {
	case "", "general":
		return team["general"]
	case "frontend":
		return team["frontend"]
	default:
		return Assistant{}
	}
}

// SaveTeam edits only the settings owned by the picker. In particular a
// project can keep its own checks, merge policy, and custom settings.
func SaveTeam(repo string, team Team) error {
	return SaveSetup(repo, team, nil)
}

func SaveSetup(repo string, team Team, additions []string) error {
	if err := team.Validate(); err != nil {
		return err
	}
	return editSettings(repo, func(fields map[string]json.RawMessage) error {
		if len(additions) > 0 {
			var registered []string
			if raw := fields["harnesses"]; raw != nil {
				if err := json.Unmarshal(raw, &registered); err != nil {
					return err
				}
			}
			for _, name := range additions {
				if !ValidExecutable(name) {
					return fmt.Errorf("invalid assistant name %q", name)
				}
				if !slices.Contains(registered, name) {
					registered = append(registered, name)
				}
			}
			data, err := json.Marshal(registered)
			if err != nil {
				return err
			}
			fields["harnesses"] = data
		}
		value, err := json.Marshal(team)
		fields["team"] = value
		return err
	})
}

func editSettings(repo string, edit func(map[string]json.RawMessage) error) error {
	path := paths.Config(repo)
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if fields == nil {
		fields = make(map[string]json.RawMessage)
	}
	if err := edit(fields); err != nil {
		return err
	}
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return writeSettings(path, append(data, '\n'), false)
}

// ApplyTeam resolves the visible choices once, before the task is snapshotted.
func (cfg *Config) ApplyTeam() error {
	t := cfg.Team
	if t == nil {
		return nil
	}
	if err := t.Validate(); err != nil {
		return err
	}
	general := t["general"]
	cfg.Profile = general.profile("general")
	cfg.Commands.Work = cfg.Profile.Work
	if a, ok := t["frontend"]; ok {
		cfg.Profiles = slices.DeleteFunc(cfg.Profiles, func(p Profile) bool { return p.Name == "frontend" })
		cfg.Profiles = append(cfg.Profiles, a.profile("frontend"))
	}
	cfg.Commands.Plan = nil
	cfg.Commands.Review = t.For("review").command(true)
	cfg.Commands.Rework = nil
	if a, ok := t["repair"]; ok {
		cfg.Commands.Rework = a.command(false)
	}
	return nil
}

func (a Assistant) profile(name string) Profile {
	return Profile{Name: name, Harness: a.Assistant, Model: a.Model, Effort: a.Effort, Work: a.command(false)}
}

func (a Assistant) Options() []string {
	var args []string
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	if a.Effort != "" {
		switch filepath.Base(a.Assistant) {
		case "codex":
			args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(a.Effort))
		case "opencode":
			args = append(args, "--variant", a.Effort)
		case "aider":
			args = append(args, "--reasoning-effort", a.Effort)
		default:
			args = append(args, "--effort", a.Effort)
		}
	}
	return args
}

func (a Assistant) command(review bool) []string {
	// Provider arguments are positional parameters, never shell source.
	script := `printf '%s\n' "$VIBEQ_PROMPT" | "$@"`
	if review {
		script = `verdict=$(printf 'Review the changes from %s to %s for this task:\n%s\nInspect the diff. Reply with exactly PASS if it meets the task or one short reason it needs repair.\n' "$VIBEQ_BASE" "$VIBEQ_COMMIT" "$VIBEQ_PROMPT" | "$@") || exit $?
printf '%s\n' "$verdict"
test "$verdict" = PASS`
	}
	return append([]string{"sh", "-c", script, "vibeq"}, a.Invocation(review)...)
}

// Invocation takes the task on stdin. Model choices are always literal argv.
func (a Assistant) Invocation(readOnly bool) []string {
	args := []string{a.Assistant}
	switch filepath.Base(a.Assistant) {
	case "grok", "claude":
		mode := "acceptEdits"
		if readOnly {
			mode = "plan"
		}
		args = append(args, "-p", "--permission-mode", mode)
	case "opencode":
		agent := "build"
		if readOnly {
			agent = "plan"
		}
		args = append(args, "run", "--agent", agent)
	case "aider":
		args = append(args, "--message-file", "/dev/stdin")
		if readOnly {
			args = append(args, "--chat-mode", "ask")
		}
	case "agent", "cursor-agent":
		args = append(args, "-p")
		if readOnly {
			args = append(args, "--mode", "plan")
		}
	case "codex":
		sandbox := "workspace-write"
		if readOnly {
			sandbox = "read-only"
		}
		args = append(args, "exec", "--sandbox", sandbox)
		return append(append(args, a.Options()...), "-")
	}
	return append(args, a.Options()...)
}

func FrontendRequest(prompt string) bool {
	prompt = strings.ToLower(strings.TrimSpace(prompt))
	return strings.HasPrefix(prompt, "design:") || strings.HasPrefix(prompt, "[ui]")
}

// UseDesignRole is shared by routing and the board's pre-start preview.
func (cfg Config) UseDesignRole(prompt string) bool {
	_, ok := cfg.Team["frontend"]
	return ok && cfg.Assignment == "" && FrontendRequest(prompt)
}

// HasProfile is evaluated against the saved team, including custom roles.
func (cfg Config) HasProfile(name string) bool {
	if name == "" {
		return false
	}
	if name == cfg.Profile.Name {
		return true
	}
	return slices.ContainsFunc(cfg.Profiles, func(p Profile) bool { return p.Name == name })
}
