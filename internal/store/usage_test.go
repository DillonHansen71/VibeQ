package store

import (
	"maps"
	"testing"
)

func TestLegacyAndChildPhaseTokens(t *testing.T) {
	n := 13
	task := Task{Parent: Parent{Profile: "general", ConfigSnapshot: `{"profile":{"name":"general","model":"old-model"},"team":{"review":{"model":"critic"}}}`},
		ModelTokens: map[string]int64{"critic": 5},
		Phases:      []PhaseAttempt{{Phase: "work", Tokens: &n}, {Phase: "acceptance", Tokens: &n}, {Phase: "model_review", Tokens: &n, Status: "failed"}},
		Subtasks:    []Subtask{{Profile: "frontend", Model: "designer", Phases: []PhaseAttempt{{Phase: "work", Tokens: &n}, {Phase: "rework", Tokens: &n}, {Phase: "acceptance"}}}},
	}
	task.includePhaseTokens()
	if !maps.Equal(task.ModelTokens, map[string]int64{"old-model": 13, UnknownModel: 13, "critic": 18, "designer": 26}) {
		t.Fatal(task.ModelTokens)
	}
}
