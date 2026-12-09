package engine

import (
	"log"
	"strconv"
	"strings"

	"vibeq/internal/store"
)

func recordUsage(st *store.Store, parent string, usage map[string]int64) {
	if err := st.AddUsage(parent, usage); err != nil {
		log.Printf("record token usage for %s: %v", parent, err)
	}
}

// Codex exec prints the resolved model in its opening banner and its final
// total on stderr. The review wrapper also leaves this stream intact.
func codexExecUsage(stderr, fallback string) map[string]int64 {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	model := fallback
	for _, line := range lines {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "model:"); ok {
			model = strings.TrimSpace(value)
			break
		}
		if strings.TrimSpace(line) == "user" {
			break
		}
	}
	n := len(lines)
	if n < 2 || strings.TrimSpace(lines[n-2]) != "tokens used" {
		return nil
	}
	count, err := strconv.ParseInt(strings.ReplaceAll(strings.TrimSpace(lines[n-1]), ",", ""), 10, 64)
	if err != nil || count < 0 {
		return nil
	}
	return map[string]int64{model: count}
}
