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
	case VibeMax, "vibe max", "max", "vibe-maxxing", "vibe maxxing", "maxxing", "vibe-maxing", "vibe maxing", "maxing":
		return VibeMax, nil
	default:
		return "", fmt.Errorf("choose a mode: vibes, vibing, or vibe-maxing")
	}
}

// ModeLabel preserves the original persisted value while presenting its current name.
func ModeLabel(mode string) string {
	if mode == VibeMax {
		return "vibe-maxing"
	}
	return mode
}
