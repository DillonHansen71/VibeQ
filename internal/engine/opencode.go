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
	"path/filepath"
	"strings"
	"time"
)

// OpenCode emits one JSON object per step, with distinct text, tool and
// accounting events. Claude and Grok use the Messages streaming format.
func runStructured(ctx context.Context, dir string, argv, env []string, prompt string, stream io.Writer, usage map[string]int64, model string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	harness := filepath.Base(argv[0])
	args := argv[1:]
	switch harness {
	case "grok":
		args = append(args, "--output-format", "streaming-messages-json", "--include-partial-messages")
	case "claude":
		args = append(args, "--verbose", "--output-format", "stream-json", "--include-partial-messages")
	case "opencode":
		args = append(args, "--format", "json")
	default:
		return "", fmt.Errorf("unsupported stream format for %s", harness)
	}
	cmd := exec.CommandContext(ctx, argv[0], args...)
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
	var result string
	if harness == "opencode" {
		missing := openCodeAttribution{messages: map[string]int64{}}
		result, err = readOpenCode(pipe, stream, usage, model, &missing)
		defer missing.resolve(ctx, dir, argv[0], usage)
	} else {
		result, err = readMessages(pipe, stream, usage, model)
	}
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil {
		if detail := trim(stderr.String()); detail != "" {
			return result, fmt.Errorf("%w: %s", err, detail)
		}
		return result, err
	}
	if waitErr != nil {
		return result, fmt.Errorf("%s: %w %s", harness, waitErr, trim(stderr.String()))
	}
	return result, nil
}

func readOpenCode(r io.Reader, stream io.Writer, usage map[string]int64, model string, missing *openCodeAttribution) (string, error) {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 4096), 16<<20)
	var text string
	for scan.Scan() {
		var event struct {
			Type, SessionID string
			Error           struct {
				Name string
				Data struct{ Message string }
			}
			Part struct {
				Text, Tool, ModelID, ProviderID, MessageID string
				Tokens                                     *struct {
					Total                    *int64
					Input, Output, Reasoning int64
					Cache                    struct{ Read, Write int64 }
				}
			}
		}
		if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
			return text, fmt.Errorf("read OpenCode output: %w", err)
		}
		p := event.Part
		switch event.Type {
		case "text":
			text = p.Text
			fmt.Fprintln(stream, text)
		case "tool_use":
			fmt.Fprintln(stream, "Using "+p.Tool)
		case "step_finish":
			if p.Tokens != nil {
				name := model
				if p.ModelID != "" {
					name = p.ModelID
					if p.ProviderID != "" {
						name = p.ProviderID + "/" + name
					}
				}
				t := p.Tokens
				count := t.Input + t.Output + t.Reasoning + t.Cache.Read + t.Cache.Write
				if t.Total != nil {
					count = *t.Total
				}
				if name == "" && event.SessionID != "" && p.MessageID != "" {
					missing.session = event.SessionID
					missing.messages[p.MessageID] += count
				} else {
					usage[name] += count
				}
			}
		case "error":
			return text, errors.New(strings.TrimSpace(event.Error.Name + " " + event.Error.Data.Message))
		}
	}
	return text, scan.Err()
}

// Some OpenCode versions put the resolved default model only in the session's
// message metadata. Match by message ID so different steps keep their model.
type openCodeAttribution struct {
	session  string
	messages map[string]int64
}

func (m *openCodeAttribution) resolve(ctx context.Context, dir, exe string, usage map[string]int64) {
	if len(m.messages) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "export", m.session)
	cmd.Dir = dir
	var session struct {
		Messages []struct {
			Info struct{ ID, ModelID, ProviderID string }
		}
	}
	if raw, err := cmd.Output(); err == nil && json.Unmarshal(raw, &session) == nil {
		for _, msg := range session.Messages {
			info := msg.Info
			count, ok := m.messages[info.ID]
			if !ok || info.ModelID == "" {
				continue
			}
			model := info.ModelID
			if info.ProviderID != "" {
				model = info.ProviderID + "/" + model
			}
			usage[model] += count
			delete(m.messages, info.ID)
		}
	}
	for _, count := range m.messages {
		usage[""] += count
	}
}
