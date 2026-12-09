package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"vibeq/internal/config"
)

// Codex exposes its native Plan mode through the app-server turn protocol.
// The completed plan item is the proposal shown to the user.
func codexPlan(ctx context.Context, dir, prompt string, assignment config.Assistant, output io.Writer, usage map[string]int64) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, assignment.Assistant, "app-server")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	waited := false
	defer func() {
		cancel()
		if !waited {
			cmd.Wait()
		}
	}()
	encoder := json.NewEncoder(stdin)
	type object = map[string]any
	request := func(id int, method string, params object) error {
		return encoder.Encode(object{"id": id, "method": method, "params": params})
	}
	if err := request(1, "initialize", object{
		"clientInfo":   object{"name": "vibeq", "version": "1"},
		"capabilities": object{"experimentalApi": true},
	}); err != nil {
		return "", err
	}
	var plan, model string
	streamed := map[string]bool{}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 16<<20)
	for scanner.Scan() {
		var msg struct {
			ID     json.RawMessage
			Method string
			Error  *struct{ Message string }
			Result struct {
				Thread          struct{ ID string }
				Model           string
				ReasoningEffort *string
			}
			Params struct {
				Item          struct{ ID, Type, Text, AggregatedOutput string }
				ItemID, Delta string
				TokenUsage    struct {
					Total struct{ InputTokens, CachedInputTokens, OutputTokens int64 }
				}
				Turn struct {
					Status string
					Error  *struct{ Message string }
				}
			}
		}
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return "", fmt.Errorf("decode Codex planning event: %w", err)
		}
		if msg.Error != nil {
			return "", fmt.Errorf("Codex Plan mode: %s", msg.Error.Message)
		}
		switch {
		case msg.Method != "" && msg.ID != nil:
			// The VibeQ approval screen owns discussion. Let the planner
			// list any unanswered questions in the proposal.
			if msg.Method == "item/tool/requestUserInput" {
				err = encoder.Encode(object{"id": msg.ID, "result": object{"answers": object{}}})
			} else {
				err = encoder.Encode(object{"id": msg.ID, "error": object{"code": -32601, "message": "Unsupported during read-only planning"}})
			}
		case string(msg.ID) == "1":
			if err = encoder.Encode(object{"method": "initialized"}); err == nil {
				err = request(2, "thread/start", object{"cwd": dir, "sandbox": "read-only", "approvalPolicy": "never", "ephemeral": true})
			}
		case string(msg.ID) == "2":
			if assignment.Model != "" {
				msg.Result.Model = assignment.Model
			}
			if assignment.Effort != "" {
				msg.Result.ReasoningEffort = &assignment.Effort
			}
			model = msg.Result.Model
			settings := object{"model": msg.Result.Model, "reasoning_effort": msg.Result.ReasoningEffort, "developer_instructions": nil}
			err = request(3, "turn/start", object{
				"threadId":          msg.Result.Thread.ID,
				"collaborationMode": object{"mode": "plan", "settings": settings},
				"input":             []object{{"type": "text", "text": prompt + "\nReturn a proposed plan in this turn. Include assumptions or open questions in the plan for the user to discuss."}},
			})
		case msg.Method == "thread/tokenUsage/updated":
			total := msg.Params.TokenUsage.Total
			usage[model] = max(0, total.InputTokens-total.CachedInputTokens) + max(0, total.OutputTokens)
		case msg.Method == "item/plan/delta" || msg.Method == "item/agentMessage/delta" || msg.Method == "item/commandExecution/outputDelta":
			if msg.Params.Delta != "" {
				io.WriteString(output, msg.Params.Delta)
				streamed[msg.Params.ItemID] = true
			}
		case msg.Method == "item/completed":
			item := msg.Params.Item
			text := item.Text
			switch item.Type {
			case "plan":
				plan = strings.TrimSpace(item.Text)
			case "agentMessage":
			case "commandExecution":
				text = item.AggregatedOutput
			default:
				continue
			}
			if streamed[item.ID] {
				fmt.Fprintln(output)
				delete(streamed, item.ID)
			} else if text != "" {
				fmt.Fprintln(output, text)
			}
		case msg.Method == "turn/completed":
			if msg.Params.Turn.Error != nil {
				return "", fmt.Errorf("Codex planning failed: %s", msg.Params.Turn.Error.Message)
			}
			if msg.Params.Turn.Status != "completed" || plan == "" {
				return "", fmt.Errorf("Codex planning turn %s without a proposal", msg.Params.Turn.Status)
			}
			return plan, nil
		}
		if err != nil {
			return "", err
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	stdin.Close()
	err = cmd.Wait()
	waited = true
	if err != nil {
		return "", fmt.Errorf("Codex planning session: %w: %s", err, trim(stderr.String()))
	}
	return "", fmt.Errorf("Codex planning session ended before returning a plan")
}
