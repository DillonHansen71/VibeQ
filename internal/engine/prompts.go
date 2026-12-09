package engine

import (
	"strings"

	"vibeq/internal/config"
)

func withInstructions(prompt, instructions string) string {
	if instructions = strings.TrimSpace(instructions); instructions != "" {
		return prompt + "\n\nProject instructions\n" + instructions
	}
	return prompt
}

// Later entries can override VIBEQ_PROMPT with a child task, an approved
// plan, or repair evidence. Extend that effective prompt as the last step.
func phaseEnv(env []string, cfg config.Config, phase string) []string {
	instructions := cfg.Prompts[phase]
	if strings.TrimSpace(instructions) == "" {
		return env
	}
	for i := len(env) - 1; i >= 0; i-- {
		if prompt, ok := strings.CutPrefix(env[i], "VIBEQ_PROMPT="); ok {
			return append(env, "VIBEQ_PROMPT="+withInstructions(prompt, instructions))
		}
	}
	return env
}
