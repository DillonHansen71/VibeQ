package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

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
	return os.IsNotExist(err) || (err == nil && strings.TrimSpace(string(data)) == "{}")
}

func (team Team) Validate() error {
	if team["general"].Assistant == "" {
		return fmt.Errorf("choose an assistant for general work")
	}
	for role, a := range team {
		if !slices.Contains([]string{"general", "frontend", "planning", "review", "repair"}, role) {
			return fmt.Errorf("unknown assistant role %q", role)
		}
		if a.Assistant != "claude" && a.Assistant != "codex" {
			return fmt.Errorf("choose Claude or Codex for %s", role)
		}
		if !slices.Contains([]string{"", "low", "medium", "high"}, a.Effort) {
			return fmt.Errorf("choose default, low, medium, or high effort for %s", role)
		}
	}
	return nil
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
	if err := team.Validate(); err != nil {
		return err
	}
	path := paths.Config(repo)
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
	fields["team"], err = json.Marshal(team)
	if err != nil {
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
		if a.Assistant == "codex" {
			args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(a.Effort))
		} else {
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
	args := []string{"sh", "-c", script, "vibeq", a.Assistant}
	if a.Assistant == "claude" {
		mode := "acceptEdits"
		if review {
			mode = "plan"
		}
		return append(append(args, "-p", "--permission-mode", mode), a.Options()...)
	}
	mode := "workspace-write"
	if review {
		mode = "read-only"
	}
	args = append(args, "exec", "--sandbox", mode)
	return append(append(args, a.Options()...), "-")
}

func FrontendRequest(prompt string) bool {
	prompt = strings.ToLower(strings.TrimSpace(prompt))
	return strings.HasPrefix(prompt, "design:") || strings.HasPrefix(prompt, "[ui]")
}
