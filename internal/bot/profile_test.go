package bot

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProfileRotationAndDisableInvalidateExistingClients(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := fixture(t)
	p, err := ReadProfile(repo, GrokBot)
	if err != nil || p.Enabled || p.Digest != "" || p.Version != "" {
		t.Fatal(p, err)
	}
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.Port = ln.Addr().(*net.TCPAddr).Port
	p.Branch = "main"
	p.Enabled = true
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); runManaged(ctx, repo, 25*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	defer ln.Close()
	p, secret, err := SaveProfile(repo, p, false)
	if err != nil || len(secret) < 32 {
		t.Fatal("enable", err)
	}
	wait := func(stage string, condition func() bool) {
		t.Helper()
		limit := time.Now().Add(6 * time.Second)
		for !condition() {
			if time.Now().After(limit) {
				t.Fatalf("waiting for %s, status %s", stage, p.ListenerStatus(repo))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	wait("port warning", func() bool { return strings.Contains(p.ListenerStatus(repo), "Port unavailable") })
	ln.Close()
	prev := p
	p, retained, err := SaveProfile(repo, p, false)
	if err != nil || retained != "" || p.Digest != prev.Digest {
		t.Fatal("unexpected key rotation", err)
	}
	if _, _, err := SaveProfile(repo, prev, true); err == nil {
		t.Fatal("stale save")
	}
	path, err := profileDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, GrokBot+".json")
	raw, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(raw), secret) || strings.Contains(file, repo) {
		t.Fatal("secret persisted in connection settings")
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	endpoint := "http://" + p.Address() + "/mcp"
	client := &http.Client{Timeout: 800 * time.Millisecond}
	status := func(token string) int {
		r, err := http.NewRequest("POST", endpoint, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(r)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		return res.StatusCode
	}
	connectKey := func(p Profile, token string) testAgent {
		t.Helper()
		s, err := OpenProfile(repo, p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		a := agentAt(t, s, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{token, http.DefaultTransport}, Timeout: 5 * time.Second}, MaxRetries: -1, DisableStandaloneSSE: true})
		a.chat = strings.Repeat("z", 64)
		return a
	}
	wait("listener", func() bool { return strings.HasPrefix(p.ListenerStatus(repo), "Listening") })
	a := connectKey(p, secret)
	id := a.send("one", "Save one")
	p.Allow = nil
	p, next, err := SaveProfile(repo, p, true)
	if err != nil || secret == next || next == "" {
		t.Fatal(err)
	}
	wait("replacement", func() bool { return strings.HasPrefix(p.ListenerStatus(repo), "Listening") && status(secret) == 401 })
	a.reject("task", args{"task_id": id})
	b := connectKey(p, next)
	if got := b.get(id); got.Request.ID != id || slices.Contains(b.toolNames(), "vibeq_submit") {
		t.Fatal(got)
	}
	p.Enabled = false
	p, _, err = SaveProfile(repo, p, false)
	if err != nil || p.Digest != "" {
		t.Fatal(err)
	}
	wait("shutdown", func() bool { return status(next) == 0 })
	b.reject("task", args{"task_id": id})
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("service still running")
	}
}

func TestProfileBoundToProjectAndPermissionChanges(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := fixture(t)
	p, err := ReadProfile(repo, GrokBuild)
	if err != nil {
		t.Fatal(err)
	}
	p.Enabled = true
	p.Branch = "main"
	p, secret, err := SaveProfile(repo, p, false)
	if err != nil || secret != "" || p.Digest != "" {
		t.Fatal(err)
	}
	s, err := OpenProfile(repo, p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.caller(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenProfile(t.TempDir(), p); err == nil {
		t.Fatal("reused a project connection")
	}
	p.Allow = nil
	if _, _, err := SaveProfile(repo, p, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.caller(nil); err == nil {
		t.Fatal("old client kept permission")
	}
	if _, err := OpenProfile(repo, p); err == nil {
		t.Fatal("reopened stale settings")
	}
	if _, err := ReadProfile(repo, "../../invalid"); err == nil {
		t.Fatal("invalid profile")
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(repo, ".config"))
	if _, err := ReadProfile(repo, Local); err == nil {
		t.Fatal(fmt.Errorf("accepted per-user settings inside a project"))
	}
}
