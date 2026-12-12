package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tasklog"
)

func readMessages(input io.Reader, stream io.Writer, usage map[string]int64, model string) (string, error) {
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), 16<<20)
	var result string
	var failed, sawResult, blockHasText bool
	var lastMessage strings.Builder
	for scan.Scan() {
		var msg struct {
			Type, Result, Model string
			ModelUsage          map[string]struct {
				InputTokens, OutputTokens, CacheReadInputTokens, CacheCreationInputTokens int64
			}
			Usage *struct {
				Input   int64 `json:"input_tokens"`
				Output  int64 `json:"output_tokens"`
				Read    int64 `json:"cache_read_input_tokens"`
				Created int64 `json:"cache_creation_input_tokens"`
			}
			IsError bool `json:"is_error"`
			Event   struct {
				Type  string
				Delta struct{ Type, Text string }
				Block struct{ Type, Name string } `json:"content_block"`
			}
		}
		if err := json.Unmarshal(scan.Bytes(), &msg); err != nil {
			return "", fmt.Errorf("read assistant output: %w", err)
		}
		switch msg.Type {
		case "system":
			if msg.Model != "" {
				model = msg.Model
			}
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
			for name, counts := range msg.ModelUsage {
				usage[name] = counts.InputTokens + counts.OutputTokens + counts.CacheReadInputTokens + counts.CacheCreationInputTokens
			}
			if len(msg.ModelUsage) == 0 && msg.Usage != nil {
				u := msg.Usage
				usage[model] = u.Input + u.Output + u.Read + u.Created
			}
			if result != "" && strings.TrimSpace(lastMessage.String()) != strings.TrimSpace(result) {
				fmt.Fprintln(stream, result)
			}
		}
	}
	if err := scan.Err(); err != nil {
		return "", err
	}
	if !sawResult {
		return "", errors.New("assistant ended without a result")
	}
	if failed {
		return result, fmt.Errorf("assistant reported an error: %s", trim(result))
	}
	return result, nil
}

func execAssistant(ctx context.Context, st *store.Store, parent, dir string, argv, env []string, stream *tasklog.Writer, a config.Assistant, step string) (result string, count *int, failure error) {
	if len(argv) == 0 {
		stream.Close()
		return "", nil, errors.New("empty command")
	}
	ctx, finish, err := beginAssistant(ctx, parent, argv[0], step)
	if err != nil {
		stream.Close()
		return "", nil, err
	}
	defer func() { failure = finish(failure) }()
	review := step == "review"
	if !review && a.Assistant != "" {
		env = withReport(env)
	}
	if filepath.Base(a.Assistant) == "codex" {
		var usage map[string]int64
		out, tokens, err := runCommand(ctx, dir, argv, env, stream, func(stderr string) { usage = codexExecUsage(stderr, a.Model) })
		if len(usage) > 0 {
			recordUsage(st, parent, usage)
			tokens = nil
		}
		return out, tokens, err
	}
	if filepath.Base(a.Assistant) != "claude" && filepath.Base(a.Assistant) != "grok" && filepath.Base(a.Assistant) != "opencode" {
		return runCommand(ctx, dir, argv, env, stream, nil)
	}
	defer stream.Close()
	values := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	prompt := values["VIBEQ_PROMPT"]
	if review {
		prompt = fmt.Sprintf("Review the changes from %s to %s for this task:\n%s\nInspect the diff. Reply with exactly PASS if it meets the task or one short reason it needs repair.", values["VIBEQ_BASE"], values["VIBEQ_COMMIT"], prompt)
	}
	args := a.Invocation(review)
	usage := map[string]int64{}
	out, err := runStructured(ctx, dir, args, env, prompt, stream, usage, a.Model)
	if err == nil && review && strings.TrimSpace(out) != "PASS" {
		err = errors.New("review requested changes")
	}
	if err != nil {
		fmt.Fprintln(stream, err)
	}
	tokens := parseTokens(out)
	if len(usage) > 0 {
		recordUsage(st, parent, usage)
		tokens = nil
	}
	if len(out) > 4000 {
		out = out[len(out)-4000:]
	}
	return out, tokens, err
}
