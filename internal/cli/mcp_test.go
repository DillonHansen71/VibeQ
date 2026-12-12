package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"vibeq/internal/cli"
)

func TestMCPCommandProcess(t *testing.T) {
	if repo := os.Getenv("VIBEQ_TEST_MCP_PROJECT"); repo != "" && strings.Contains(filepath.Base(os.Args[0]), ".test") {
		os.Exit(cli.Run([]string{"--repo", repo, "mcp", "--name", "Grok Bot", "--branch", "main", "--allow", "submit,reply"}))
	}
}

func TestBotCommandServesStdioAndStripsTheBearerToken(t *testing.T) {
	repo := initRepo(t)
	writeConfig(t, repo)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	guard := `#!/bin/sh
if test -n "$VIBEQ_MCP_TOKEN"; then echo "git inherited a token" >&2; exit 9; fi
exec "$TEST_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(guard), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPCommandProcess$")
	var log bytes.Buffer
	cmd.Stderr = &log
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"VIBEQ_TEST_MCP_PROJECT="+repo, "TEST_REAL_GIT="+real, "VIBEQ_MCP_TOKEN=secret-must-not-appear-in-the-logs")
	client := mcp.NewClient(&mcp.Implementation{Name: "stdio-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "vibeq_submit", Arguments: map[string]any{
		"request_id": "first", "description": "Write a welcome message", "save_for_later": true,
	}})
	if err != nil || result.IsError {
		t.Fatal(err, result)
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	tasks := snap(t, repo).Tasks
	if len(tasks) != 1 || !strings.Contains(string(raw), tasks[0].ID) || tasks[0].Status != "backlog" || tasks[0].Requester != "Grok Bot" {
		t.Fatal(tasks, string(raw))
	}
	if strings.Contains(log.String(), "secret-") {
		t.Fatal("logged the token")
	}
}

func TestBotRejectsUnsafeStartupOptions(t *testing.T) {
	repo := initRepo(t)
	writeConfig(t, repo)
	t.Setenv("VIBEQ_MCP_TOKEN", "")
	for _, bad := range [][]string{
		{"--allow", "submit,superuser"},
		{"--allow", "publish"},
		{"--mode", "vibe-max"},
		{"--branch", "missing"},
		{"--http", "127.0.0.1:0"},
		{"--http", "0.0.0.0:0"},
		{"--token", "secret"},
	} {
		if cli.Run(append([]string{"--repo", repo, "mcp", "--branch", "main"}, bad...)) == 0 {
			t.Fatal("accepted", bad)
		}
	}
}
