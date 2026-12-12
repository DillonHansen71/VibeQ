package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

const DefaultCallMinutes = 10

// AssistantLimit applies to calls across roles in one project. Zero
// parallel leaves scheduling to the normal queue. Zero minutes inherits
// the standard ten-minute timeout. Neither choice blocks new calls.
type AssistantLimit struct {
	Parallel int `json:"parallel,omitempty"`
	Minutes  int `json:"minutes,omitempty"`
}

func (l AssistantLimit) TimeoutMinutes() int {
	if l.Minutes == 0 {
		return DefaultCallMinutes
	}
	return l.Minutes
}

type AssistantLimits map[string]AssistantLimit

// Use the program name, not an installation path or model name. Group
// project scripts separately from guided assistants and their aliases.
func AssistantKey(executable string) string {
	key := filepath.Base(executable)
	switch key {
	case "", ".", "..", "/":
		return ""
	case "sh", "dash", "bash", "zsh", "cmd", "powershell", "pwsh", "true", "false", "test", "echo", "env":
		return "custom"
	}
	if len(key) > 160 || strings.IndexFunc(key, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)
	}) >= 0 {
		return "custom"
	}
	return key
}

func (limits AssistantLimits) validate() error {
	for name, l := range limits {
		if name == "" || AssistantKey(name) != name {
			return errors.New("choose an assistant by program name in /limits")
		}
		if l.Parallel < 0 || l.Parallel > 1024 || l.Minutes < 0 || l.Minutes > 1440 {
			return fmt.Errorf("check the limits for %s. Use up to 1024 calls and 1440 minutes, or zero for the default", name)
		}
	}
	return nil
}

// SaveAssistantLimit edits only the selected entry. A second terminal
// can change other assistants without losing its settings.
func SaveAssistantLimit(repo, name string, previous, next AssistantLimit) error {
	if err := (AssistantLimits{name: next}).validate(); err != nil {
		return err
	}
	return editSettings(repo, func(fields map[string]json.RawMessage) error {
		var limits AssistantLimits
		if raw := fields["assistant_limits"]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &limits); err != nil {
				return err
			}
		}
		if limits[name] != previous {
			return errors.New("this limit changed in another window. Refresh before editing it")
		}
		if limits == nil {
			limits = AssistantLimits{}
		}
		if next == (AssistantLimit{}) {
			delete(limits, name)
		} else {
			limits[name] = next
		}
		if err := limits.validate(); err != nil {
			return err
		}
		if len(limits) == 0 {
			delete(fields, "assistant_limits")
			return nil
		}
		value, err := json.Marshal(limits)
		fields["assistant_limits"] = value
		return err
	})
}
