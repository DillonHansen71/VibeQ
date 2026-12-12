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

// Only guided work assistants get this request. Preserve the exact task
// text passed to custom commands and the strict review verdict format.
func withReport(env []string) []string {
	const instructions = `

When you finish, write a short handoff in plain language for the person who asked. Use up to three separate lines in your final response. Start the first line with VIBEQ_SUMMARY= and explain what changed. Start the next with VIBEQ_TRY= and give a brief action and expected result in the app. If something still needs a person's attention or could not be verified, add a line starting with VIBEQ_NOTE=. Omit inapplicable lines. Keep each line under 240 characters. Leave out code, file paths, shell commands, private data and credentials. Do not put these lines in project files.`
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], "VIBEQ_PROMPT=") {
			return append(env, env[i]+instructions)
		}
	}
	return env
}
