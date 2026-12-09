package config

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// The app server resolves project settings and account-specific models in
// the same context as the interactive CLI. No thread or model turn is started.
func codexCatalog(repo, name string) (ModelCatalog, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "app-server")
	cmd.Dir = repo
	input, err := cmd.StdinPipe()
	if err != nil {
		return ModelCatalog{}, false
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return ModelCatalog{}, false
	}
	if err = cmd.Start(); err != nil {
		return ModelCatalog{}, false
	}
	defer func() { input.Close(); cancel(); cmd.Wait() }()
	writer, reader := json.NewEncoder(input), json.NewDecoder(output)
	type object = map[string]any
	id := 0
	request := func(method string, params object, dest any) bool {
		id++
		if writer.Encode(object{"id": id, "method": method, "params": params}) != nil {
			return false
		}
		for {
			var reply struct {
				ID     int
				Result json.RawMessage
			}
			if reader.Decode(&reply) != nil {
				return false
			}
			if reply.ID == id {
				return len(reply.Result) > 0 && json.Unmarshal(reply.Result, dest) == nil
			}
		}
	}
	var ignored struct{}
	if !request("initialize", object{"clientInfo": object{"name": "vibeq", "version": "1"}}, &ignored) || writer.Encode(object{"method": "initialized"}) != nil {
		return ModelCatalog{}, false
	}
	var settings struct{ Config struct{ Model string } }
	request("config/read", object{"cwd": repo}, &settings)
	c := ModelCatalog{Default: settings.Config.Model, Efforts: map[string][]string{}}
	params := object{"limit": 100}
	for {
		var page struct {
			Data []struct {
				Model                     string
				IsDefault                 bool
				SupportedReasoningEfforts []struct{ ReasoningEffort string }
			}
			NextCursor string
		}
		if !request("model/list", params, &page) {
			return ModelCatalog{}, false
		}
		for _, m := range page.Data {
			var levels []string
			if m.SupportedReasoningEfforts != nil {
				levels = []string{}
			}
			for _, l := range m.SupportedReasoningEfforts {
				levels = append(levels, l.ReasoningEffort)
			}
			c.add(m.Model, levels)
			if c.Default == "" && m.IsDefault {
				c.Default = m.Model
			}
		}
		if page.NextCursor == "" {
			break
		}
		params["cursor"] = page.NextCursor
	}
	c.Efforts[""] = c.Efforts[c.Default]
	return c, len(c.Models) > 0
}
