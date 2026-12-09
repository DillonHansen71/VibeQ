package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/tasklog"
)

// Guided Claude sessions emit public text deltas while running. Keep the
// final result separate so planning and review still consume one answer.
func runClaude(ctx context.Context, dir string, args, env []string, prompt string, stream io.Writer) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args = append(args, "--verbose", "--output-format", "stream-json", "--include-partial-messages")
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(prompt)
	var stderr bytes.Buffer
	cmd.Stderr = io.MultiWriter(&stderr, stream)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err = cmd.Start(); err != nil {
		return "", err
	}
	result, readErr := readClaude(pipe, stream)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		if detail := trim(stderr.String()); detail != "" {
			return result, fmt.Errorf("%w: %s", readErr, detail)
		}
		return result, readErr
	}
	if waitErr != nil {
		return result, fmt.Errorf("claude: %w: %s", waitErr, trim(stderr.String()))
	}
	return result, nil
}

func readClaude(input io.Reader, stream io.Writer) (string, error) {
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), 16<<20)
	var result string
	var failed, sawResult, blockHasText bool
	var lastMessage strings.Builder
	for scan.Scan() {
		var msg struct {
			Type, Result string
			IsError      bool `json:"is_error"`
			Event        struct {
				Type  string
				Delta struct{ Type, Text string }
				Block struct{ Type, Name string } `json:"content_block"`
			}
		}
		if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
			return "", fmt.Errorf("read Claude output: %w", err)
		}
		switch msg.Type {
		case "stream_event":
			switch msg.Event.Type {
			case "message_start":
				lastMessage.Reset()
			case "content_block_delta":
				if msg.Event.Delta.Type == "text_delta" {
					io.WriteString(stream, msg.Event.Delta.Text)
					lastMessage.WriteString(msg.Event.Delta.Text)
					blockHasText = true
				}
			case "content_block_start":
				if msg.Event.Block.Type == "tool_use" {
					fmt.Fprintf(stream, "\nUsing %s\n", msg.Event.Block.Name)
				}
			case "content_block_stop":
				if blockHasText {
					blockHasText = false
					fmt.Fprintln(stream)
				}
			}
		case "result":
			result, failed, sawResult = msg.Result, msg.IsError, true
			if result != "" && strings.TrimSpace(lastMessage.String()) != strings.TrimSpace(result) {
				fmt.Fprintln(stream, result)
			}
		}
	}
	if err := scan.Err(); err != nil {
		return "", err
	}
	if !sawResult {
		return "", errors.New("Claude ended without a result")
	}
	if failed {
		return result, fmt.Errorf("Claude reported an error: %s", trim(result))
	}
	return result, nil
}

func execAssistant(ctx context.Context, dir string, argv, env []string, stream *tasklog.Writer, a config.Assistant, review bool) (string, *int, error) {
	if a.Assistant != "claude" {
		return execCmd(ctx, dir, argv, env, stream)
	}
	defer stream.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	values := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	mode, prompt := "acceptEdits", values["VIBEQ_PROMPT"]
	if review {
		mode = "plan"
		prompt = fmt.Sprintf("Review the changes from %s to %s for this task:\n%s\nInspect the diff. Reply with exactly PASS if it meets the task or one short reason it needs repair.", values["VIBEQ_BASE"], values["VIBEQ_COMMIT"], prompt)
	}
	args := append([]string{"-p", "--permission-mode", mode}, a.Options()...)
	out, err := runClaude(ctx, dir, args, env, prompt, stream)
	if err == nil && review && strings.TrimSpace(out) != "PASS" {
		err = errors.New("review requested changes")
	}
	if err != nil {
		fmt.Fprintln(stream, err)
	}
	tokens := parseTokens(out)
	if len(out) > 4000 {
		out = out[len(out)-4000:]
	}
	return out, tokens, err
}
