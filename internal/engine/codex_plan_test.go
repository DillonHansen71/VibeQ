package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
)

func TestGuidedCodexPlanUsesSelectedModelAndEffort(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "turn.json")
	t.Setenv("PLAN_TRACE", trace)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	// The provider's startup default differs from the user's selection.
	err := os.WriteFile(filepath.Join(dir, "codex"), []byte(`#!/bin/sh
set -eu
read -r initialize
echo '{"id":1,"result":{}}'
read -r initialized
read -r start
echo '{"id":2,"result":{"thread":{"id":"test"},"model":"provider-default","reasoningEffort":"low"}}'
IFS= read -r turn
printf '%s\n' "$turn" > "$PLAN_TRACE"
echo '{"method":"item/plan/delta","params":{"itemId":"plan1","delta":"Proposed "}}'
echo '{"method":"item/plan/delta","params":{"itemId":"plan1","delta":"work"}}'
echo '{"method":"item/completed","params":{"item":{"id":"plan1","type":"plan","text":"Proposed work"}}}'
echo '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":15,"outputTokens":3}}}}'
echo '{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"total":{"inputTokens":30,"cachedInputTokens":10,"outputTokens":5}}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"completed"}}}'
`), 0755)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	usage := map[string]int64{}
	_, err = codexPlan(t.Context(), dir, "Plan the work", config.Assistant{Assistant: "codex", Model: "chosen-model", Effort: "high"}, &output, usage)
	if err != nil {
		t.Fatal(err)
	}
	if usage["chosen-model"] != 25 {
		t.Fatal(usage)
	}
	if got := output.String(); got != "Proposed work\n" {
		t.Fatalf("unexpected streamed plan %q", got)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var msg struct {
		Params struct {
			CollaborationMode struct {
				Settings struct {
					Model  string
					Effort string `json:"reasoning_effort"`
				}
			}
		}
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	settings := msg.Params.CollaborationMode.Settings
	if settings.Model != "chosen-model" || settings.Effort != "high" {
		t.Fatalf("incorrect plan settings: %+v", settings)
	}
}
