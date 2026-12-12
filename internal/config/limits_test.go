package config

import (
	"encoding/json"
	"os"
	"testing"

	"vibeq/internal/paths"
)

func TestAssistantLimitsPreserveSettingsAndCheckStaleEditors(t *testing.T) {
	repo := t.TempDir()
	if err := Save(repo, Default()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config(repo), []byte(`{"parallel_tasks":4,"unknown_setting":"retained"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var zero AssistantLimit
	one := AssistantLimit{Parallel: 1, Minutes: 5}
	two := AssistantLimit{Parallel: 2}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(SaveAssistantLimit(repo, "writer", zero, one))
	must(SaveAssistantLimit(repo, "designer", zero, two))
	if err := SaveAssistantLimit(repo, "writer", zero, two); err == nil {
		t.Fatal("stale change accepted")
	}
	q, err := ReadQueue(repo)
	must(err)
	if q.ParallelTasks != 4 || q.AssistantLimits["writer"] != one || q.AssistantLimits["designer"] != two {
		t.Fatal(q)
	}
	must(SaveAssistantLimit(repo, "writer", one, zero))
	must(SaveAssistantLimit(repo, "designer", two, zero))
	data, err := os.ReadFile(paths.Config(repo))
	must(err)
	var fields map[string]any
	must(json.Unmarshal(data, &fields))
	if fields["unknown_setting"] != "retained" || fields["assistant_limits"] != nil {
		t.Fatal(fields)
	}
	for _, bad := range []AssistantLimit{{Parallel: -1}, {Minutes: -3}, {Minutes: 1441}, {Parallel: 1025}} {
		if SaveAssistantLimit(repo, "writer", zero, bad) == nil {
			t.Fatal(bad)
		}
	}
	for _, name := range []string{"", "/tmp/bin/codex", "../prog", "bad\nname", "bad\x1bkey"} {
		if SaveAssistantLimit(repo, name, zero, two) == nil {
			t.Fatal(name)
		}
	}
	if AssistantKey("/usr/local/bin/codex") != "codex" || AssistantKey("/bin/sh") != "custom" {
		t.Fatal("private path retained")
	}
}
