package config

import (
	"fmt"
	"strings"
)

const (
	Vibes   = "vibes"
	Vibing  = "vibing"
	VibeMax = "vibe-max"
)

func ParseMode(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case Vibes:
		return Vibes, nil
	case Vibing:
		return Vibing, nil
	case VibeMax, "vibe max", "max":
		return VibeMax, nil
	default:
		return "", fmt.Errorf("choose a mode: vibes, vibing, or vibe-max")
	}
}
