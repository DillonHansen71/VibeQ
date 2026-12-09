package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibeq/internal/tasklog"
)

func TestCommandOutputArrivesBeforeExit(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	type result struct {
		out    string
		tokens *int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		out, tokens, err := execCmd(ctx, dir, []string{"sh", "-c", `printf 'from stdout\n'; printf 'partial stderr' >&2; while test ! -f resume; do sleep 0.02; done; printf '\nVIBEQ_TOKENS=71\n';exit 3`}, nil, tasklog.Open(dir, "first", "Work"))
		done <- result{out, tokens, err}
	}()
	for {
		got, err := tasklog.Tail(dir, "first")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "from stdout\npartial stderr") {
			break
		}
		select {
		case res := <-done:
			t.Fatalf("command exited before its output was visible: %v", res.err)
		case <-ctx.Done():
			t.Fatal("timed out waiting for live output")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "resume"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.err == nil || res.tokens == nil || *res.tokens != 71 || !strings.Contains(res.out, "partial stderr") {
		t.Fatalf("lost command evidence: %+v", res)
	}
}

func TestClaudeStreamOnlyShowsPublicOutput(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"internal"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_stop"}}`,
		`{"type":"result","result":"hello"}`,
	}, "\n")
	var out strings.Builder
	got, err := readMessages(strings.NewReader(input), &out, map[string]int64{}, "")
	if err != nil || got != "hello" || out.String() != "hello\n" {
		t.Fatalf("%q %q %v", got, out.String(), err)
	}
}
