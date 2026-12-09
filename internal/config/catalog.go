package config

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A nil effort list means the CLI did not publish capability information.
// An explicitly empty list means this model has no selectable variants.
type ModelCatalog struct {
	Default string
	Models  []string
	Efforts map[string][]string
}

func (c *ModelCatalog) add(model string, efforts []string) {
	if model == "" {
		return
	}
	if !slices.Contains(c.Models, model) {
		c.Models = append(c.Models, model)
	}
	c.Efforts[model] = efforts
}

func LoadCatalog(repo, name string) ModelCatalog {
	c := ModelCatalog{Efforts: map[string][]string{}}
	run := func(stdin string, args ...string) []byte {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader(stdin)
		cmd.WaitDelay = time.Second
		data, _ := cmd.Output()
		return data
	}
	switch filepath.Base(name) {
	case "codex":
		if catalog, ok := codexCatalog(repo, name); ok {
			return catalog
		}
		c.codex(run)
	case "grok":
		c.grok(run)
	case "opencode":
		c.opencode(run)
	case "claude":
		c.claude(run)
	}
	return c
}

type catalogCommand func(string, ...string) []byte

func (c *ModelCatalog) codex(run catalogCommand) {
	var data struct {
		Models []struct {
			Slug, Visibility string
			Supported        []struct{ Effort string } `json:"supported_reasoning_levels"`
		}
	}
	if json.Unmarshal(run("", "debug", "models"), &data) != nil || len(data.Models) == 0 {
		_ = json.Unmarshal(run("", "debug", "models", "--bundled"), &data)
	}
	for _, m := range data.Models {
		if m.Visibility == "hide" || m.Visibility == "hidden" {
			continue
		}
		var levels []string
		if m.Supported != nil {
			levels = []string{}
		}
		for _, l := range m.Supported {
			levels = append(levels, l.Effort)
		}
		c.add(m.Slug, levels)
	}
}

func (c *ModelCatalog) grok(run catalogCommand) {
	// Running models refreshes the account catalog. Read only model
	// capabilities from its cache; the file also contains auth settings.
	list := string(run("", "models"))
	home := os.Getenv("GROK_HOME")
	if home == "" {
		userHome, _ := os.UserHomeDir()
		home = filepath.Join(userHome, ".grok")
	}
	raw, _ := os.ReadFile(filepath.Join(home, "models_cache.json"))
	var cache struct {
		Models map[string]struct {
			Info struct {
				Hidden           bool
				ReasoningEfforts []struct{ ID, Value string } `json:"reasoning_efforts"`
				Supports         *bool                        `json:"supports_reasoning_effort"`
			}
		}
	}
	_ = json.Unmarshal(raw, &cache)
	var names []string
	var def string
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[0] == "*" || fields[0] == "-") {
			names = append(names, fields[1])
			if fields[0] == "*" {
				def = fields[1]
			}
		}
	}
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(cache.Models))
	}
	for _, name := range names {
		m := cache.Models[name].Info
		if m.Hidden {
			continue
		}
		var levels []string
		if m.Supports != nil && !*m.Supports {
			levels = []string{}
		}
		for _, e := range m.ReasoningEfforts {
			v := e.Value
			if v == "" {
				v = e.ID
			}
			levels = append(levels, v)
		}
		c.add(name, levels)
	}
	c.Default = def
	c.Efforts[""] = c.Efforts[def]
}

func (c *ModelCatalog) opencode(run catalogCommand) {
	// The CLI emits a provider/model heading followed by indented JSON.
	scan := bufio.NewScanner(bytes.NewReader(run("", "models", "--verbose")))
	scan.Buffer(make([]byte, 4096), 4<<20)
	var heading string
	var object strings.Builder
	for scan.Scan() {
		line := scan.Text()
		if object.Len() == 0 && line != "{" {
			heading = strings.TrimSpace(line)
			continue
		}
		object.WriteString(line)
		object.WriteByte('\n')
		if line != "}" {
			continue
		}
		var m struct {
			ID, ProviderID string
			Variants       map[string]json.RawMessage
		}
		if json.Unmarshal([]byte(object.String()), &m) == nil && m.ID != "" && heading == m.ProviderID+"/"+m.ID {
			levels := slices.Sorted(maps.Keys(m.Variants))
			if m.Variants != nil && levels == nil {
				levels = []string{}
			}
			c.add(heading, levels)
		}
		object.Reset()
	}
	var settings struct{ Model string }
	if json.Unmarshal(run("", "debug", "config"), &settings) == nil && settings.Model != "" {
		c.Default = settings.Model
		c.Efforts[""] = c.Efforts[c.Default]
	}
}

func (c *ModelCatalog) claude(run catalogCommand) {
	const init = `{"type":"control_request","request_id":"catalog","request":{"subtype":"initialize"}}`
	data := run(init+"\n", "-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json", "--no-session-persistence")
	for _, line := range bytes.Split(data, []byte("\n")) {
		var msg struct {
			Response struct {
				Response struct {
					Models []struct {
						Value, ResolvedModel  string
						SupportsEffort        *bool
						SupportedEffortLevels []string
					}
				}
			}
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		for _, m := range msg.Response.Response.Models {
			levels := m.SupportedEffortLevels
			if m.SupportsEffort != nil && !*m.SupportsEffort {
				levels = []string{}
			}
			if m.Value == "default" || m.Value == "" {
				c.Default = m.ResolvedModel
				c.Efforts[""] = levels
				continue
			}
			c.add(m.Value, levels)
		}
	}
}
