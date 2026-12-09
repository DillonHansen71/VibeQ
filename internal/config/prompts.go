package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SavePrompt edits just the selected phase, preserving other project settings.
func SavePrompt(repo, phase, text string) error {
	switch phase {
	case "plan", "work", "validation", "rework":
	default:
		return fmt.Errorf("unknown prompt phase %q", phase)
	}
	return editSettings(repo, func(fields map[string]json.RawMessage) error {
		var prompts map[string]string
		if raw := fields["prompts"]; raw != nil {
			if err := json.Unmarshal(raw, &prompts); err != nil {
				return err
			}
		}
		if prompts == nil {
			prompts = make(map[string]string)
		}
		if text = strings.TrimSpace(text); text == "" {
			delete(prompts, phase)
		} else {
			prompts[phase] = text
		}
		if len(prompts) == 0 {
			delete(fields, "prompts")
			return nil
		}
		data, err := json.Marshal(prompts)
		fields["prompts"] = data
		return err
	})
}
