package alerts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"vibeq/internal/store"
	"vibeq/internal/userstate"
)

func privateProject(t *testing.T) (string, *store.Store) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return repo, st
}

func TestAlertsGroupCurrentDecisionsAndRespectRecap(t *testing.T) {
	repo, st := privateProject(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	insert := func(id, status string) {
		t.Helper()
		must(st.InsertParent(store.Parent{ID: id, Status: status, TargetBranch: "PRIVATE branch", Requester: "PRIVATE sender", Prompt: "PRIVATE title", CandidateCommit: "edits"}))
	}
	now := time.Now().UTC()
	var sent []string
	w := watcher{repo: repo, deliver: func(ctx context.Context, msg string) error { sent = append(sent, msg); return nil }}
	defer w.close()
	poll := func(after time.Duration, count int) {
		t.Helper()
		now = now.Add(after)
		must(w.poll(t.Context(), now))
		if len(sent) != count {
			t.Fatalf("wanted %d notices, got %q", count, sent)
		}
	}
	insert("already", "merge_pending")
	poll(0, 0)
	if w.st != nil {
		t.Fatal("opened DB while off")
	}
	p, err := Save(repo, "", All)
	must(err)
	poll(0, 0)
	if _, err := Save(repo, "", Off); err == nil {
		t.Fatal("stale save")
	}
	must(st.LinkReview("already", "https://github.com/example/example/pull/1", "open"))
	poll(0, 0)
	insert("a", "merge_pending")
	insert("b", "running")
	must(st.OpenInput(store.InputRequest{ParentID: "b", Summary: "PRIVATE question", Phase: "work", BlockedTransition: "work"}))
	insert("c", "complete")
	poll(time.Second, 1)
	if sent[0] != "2 decisions waiting · 1 request finished\nOpen /recap in VibeQ." {
		t.Fatal(sent)
	}
	poll(2*minInterval, 1)
	must(st.LinkReview("a", "https://github.com/example/example/pull/2", "open"))
	poll(0, 1)
	// Restart with active decisions on file. A changed proposal produces
	// one fresh notice, and repeating the same one stays quiet.
	w.close()
	inputs, err := st.ListOpenInputs()
	must(err)
	must(st.Answer(inputs[0], store.Turn{Role: "assistant", Message: "PRIVATE change", Proposal: "PRIVATE plan", Action: "retry"}, false))
	poll(time.Second, 2)
	if !strings.Contains(sent[1], "1 decision waiting") {
		t.Fatal(sent)
	}
	insert("fast", "merge_pending")
	poll(time.Second, 2)
	must(st.SetStatus("fast", "complete"))
	poll(minInterval, 3)
	if strings.Contains(sent[2], "decision") || !strings.Contains(sent[2], "1 request finished") {
		t.Fatal(sent)
	}
	insert("read", "merge_pending")
	cursor, err := st.EventCursor()
	must(err)
	must(st.MarkSeen(cursor))
	poll(minInterval, 3)
	p, err = Save(repo, p.Version, Decisions)
	must(err)
	insert("no-notice", "complete")
	poll(minInterval, 3)
	insert("other", "merge_pending")
	poll(minInterval, 4)
	dir, err := userstate.Dir(repo, "alerts")
	must(err)
	file := filepath.Join(dir, fileName)
	raw, err := os.ReadFile(file)
	must(err)
	if strings.Contains(string(raw), "PRIVATE") || strings.Contains(strings.Join(sent, ""), "PRIVATE") {
		t.Fatal("leaked project text")
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	_, err = Save(repo, p.Version, Off)
	must(err)
	insert("off", "merge_pending")
	poll(minInterval, 4)
	if w.st != nil {
		t.Fatal("kept store open while disabled")
	}
}

func TestRetryDoesNotResurrectResolvedDecisions(t *testing.T) {
	repo, st := privateProject(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := Save(repo, "", Decisions)
	must(err)
	count := 0
	now := time.Now().UTC()
	w := watcher{repo: repo, deliver: func(ctx context.Context, s string) error { count++; return errors.New("desktop unavailable") }}
	defer w.close()
	must(st.InsertParent(store.Parent{ID: "task", Status: "merge_pending"}))
	must(w.poll(t.Context(), now))
	saved, err := Read(repo)
	must(err)
	if saved.Cursor != p.Cursor || saved.Issue == "" || saved.RetryAt.Before(now) || count != 1 {
		t.Fatal(saved, count)
	}
	must(w.poll(t.Context(), now.Add(time.Second)))
	must(st.SetStatus("task", "complete"))
	must(w.poll(t.Context(), now.Add(retryDelay)))
	saved, err = Read(repo)
	must(err)
	if saved.Issue != "" || count != 1 || saved.Cursor <= p.Cursor {
		t.Fatal(saved, count)
	}
	// A simultaneous disable wins over the previous worker's cursor.
	must(st.InsertParent(store.Parent{ID: "task2", Status: "merge_pending"}))
	w.deliver = func(context.Context, string) error { count++; _, err := Save(repo, p.Version, Off); return err }
	must(w.poll(t.Context(), now.Add(2*retryDelay)))
	current, err := Read(repo)
	must(err)
	if current.Mode != Off || count != 2 {
		t.Fatal(current, count)
	}
}

func TestWorkerSampleUsesOnlyFakeDesktop(t *testing.T) {
	_, args, err := command("darwin", "sample")
	if err != nil || args[len(args)-1] != "sample" || strings.Contains(args[1], "sample") {
		t.Fatal(args, err)
	}
	if _, _, err := command("unknown", "sample"); err == nil {
		t.Fatal("unknown desktop")
	}
	// Never send a real OS alert when testing.
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	fake := filepath.Join(bin, "notify-send")
	output := filepath.Join(bin, "result")
	t.Setenv("SAMPLE_FILE", output)
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SAMPLE_FILE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if commandName, _, _ := command(runtime.GOOS, "sample"); commandName != "notify-send" {
		t.Skip("Linux helper")
	}
	if err := Test(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(output)
	if err != nil || !strings.Contains(string(b), "Test alert") || !strings.Contains(string(b), "--app-name=VibeQ") {
		t.Fatal(string(b), err)
	}
	if err := os.Remove(fake); err != nil {
		t.Fatal(err)
	}
	if err := Test(t.Context()); err == nil {
		t.Fatal("missing desktop")
	}
}
