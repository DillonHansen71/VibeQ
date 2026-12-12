package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func TestWorkerLimitsDifferentAssistantsAndLiveSettings(t *testing.T) {
	repo, gates := gatedProject(t)
	cfg, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	program := func(name string) string {
		path := filepath.Join(gates, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+cfg.Commands.Work[2]), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	writer, designer := program("writer"), program("designer")
	cfg.Commands.Work = []string{writer}
	cfg.Profiles = []config.Profile{{Name: "layout", Harness: designer, Work: []string{designer}}}
	cfg.ParallelTasks = 4
	cfg.AutoMerge = false
	first := config.AssistantLimit{Parallel: 1, Minutes: 15}
	cfg.AssistantLimits = config.AssistantLimits{"writer": first}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		run(t, repo, "submit", "--branch", "main", name)
	}
	run(t, repo, "submit", "--branch", "main", "--assign", "layout", "layout")
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, wait := startQueue(t, repo)
	inspect := func(running, waiting int) bool {
		calls, err := st.ActiveCalls("")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range engine.AssistantLoads(nil, nil, calls) {
			if a.Name == "writer" && a.Running == running && a.Waiting == waiting && hasGate(gates, "work-layout") {
				return true
			}
		}
		return false
	}
	awaitCondition(t, "one writer, two waiting and designer running", func() bool { return inspect(1, 2) })
	out := commandOutput(t, repo, "assistants", "--json")
	var report struct {
		Parallel   int                    `json:"parallel_tasks"`
		Assistants []engine.AssistantLoad `json:"assistants"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Parallel != 4 || strings.Contains(out, gates) || strings.Contains(out, "VIBEQ_") {
		t.Fatal(out)
	}
	text := commandOutput(t, repo, "assistants")
	if !strings.Contains(text, "writer · 1 running · 2 waiting") || !strings.Contains(text, "designer · 1 running") {
		t.Fatal(text)
	}
	found := 0
	for _, task := range snap(t, repo).Tasks {
		if task.Call != nil && task.Call.Waiting() && task.Progress() == "Waiting for writer" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected two waiting tasks, got %d", found)
	}
	second := config.AssistantLimit{Parallel: 2, Minutes: 5}
	if err := config.SaveAssistantLimit(repo, "writer", first, second); err != nil {
		t.Fatal(err)
	}
	awaitCondition(t, "limit increased", func() bool { return inspect(2, 1) })
	calls, err := st.ActiveCalls("")
	if err != nil {
		t.Fatal(err)
	}
	hadOld, hadNew := false, false
	for _, c := range calls {
		if c.Name == "writer" && !c.Waiting() {
			hadOld = hadOld || c.Minutes == 15
			hadNew = hadNew || c.Minutes == 5
		}
	}
	if !hadOld || !hadNew {
		t.Fatal(calls)
	}
	if err := config.SaveAssistantLimit(repo, "writer", second, first); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c", "layout"} {
		signalGate(t, gates, "allow-"+name)
	}
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	if calls, err := st.ActiveCalls(""); err != nil || len(calls) != 0 {
		t.Fatal(calls, err)
	}
	for _, task := range snap(t, repo).Tasks {
		if task.Status != "merge_pending" || task.Call != nil {
			t.Fatal(task.Parent)
		}
	}
}

func TestCallCleanupAfterCancelAndRestart(t *testing.T) {
	repo, gates := gatedProject(t)
	run(t, repo, "submit", "--branch", "main", "test")
	cancel, wait := startQueue(t, repo)
	awaitCondition(t, "work started", func() bool { return hasGate(gates, "work-test") })
	cancel()
	if wait() == nil {
		t.Fatal("cancel should interrupt work")
	}
	s := snap(t, repo)
	if s.Tasks[0].Call != nil {
		t.Fatal("call retained on clean stop")
	}
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.RecordCall(store.AssistantCall{Task: s.Tasks[0].ID, Name: "stale", Step: "plan", QueuedAt: store.Now()}); err != nil {
		t.Fatal(err)
	}
	signalGate(t, gates, "allow-test")
	signalGate(t, gates, "allow-merges")
	run(t, repo, "worker", "--once")
	if c, err := st.ActiveCalls(""); err != nil || len(c) != 0 {
		t.Fatal(c, err)
	}
}
