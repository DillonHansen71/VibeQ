package bot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"vibeq/internal/store"
)

const testSecret = "test-only-bearer-5a86-4bbc-86ba-0edae5fd2e56"

type bearer struct {
	secret string
	rt     http.RoundTripper
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.secret)
	return b.rt.RoundTrip(req)
}

func TestLoopbackAuthenticationAndLimits(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0", "192.0.2.4:0", "test.invalid:0"} {
		if ln, err := Listen(addr); err == nil {
			ln.Close()
			t.Errorf("accepted %s", addr)
		}
	}
	o := Options{Repo: fixture(t), Name: "Bot", Connection: "http"}
	s, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, secret := range []string{"", "short", testSecret + "\n", strings.Repeat("x", 513)} {
		if _, err := s.Handler(secret); err == nil {
			t.Fatal("accepted invalid secret")
		}
	}
	h, err := s.Handler(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host, origin, path, secret string
		duplicate                  bool
		status                     int
	}{
		{"127.0.0.1", "", "/mcp", "", false, 401},
		{"127.0.0.1", "", "/mcp", testSecret + "bad", false, 401},
		{"127.0.0.1", "", "/mcp", testSecret, true, 401},
		{"127.0.0.1", "null", "/mcp", testSecret, false, 403},
		{"127.0.0.1", "https://example.test", "/mcp", testSecret, false, 403},
		{"other.test", "", "/mcp", testSecret, false, 403},
		{"127.0.0.1", "", "/mcp?token=" + testSecret, testSecret, false, 404},
		{"127.0.0.1", "", "/other", testSecret, false, 404},
		{"127.0.0.1", "", "/mcp", testSecret, false, 413},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+tc.path, strings.NewReader("{}"))
		if tc.secret != "" {
			r.Header.Set("Authorization", "Bearer "+tc.secret)
		}
		if tc.duplicate {
			r.Header.Add("Authorization", "Bearer "+tc.secret)
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.status == 413 {
			r.ContentLength = maxMessage + 1
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), testSecret) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(tc.status, w.Code, w.Body.String())
		}
	}
}

func TestAuthenticatedStreamReconnectAndShutdown(t *testing.T) {
	o := Options{Repo: fixture(t), Name: "Bot", Connection: "http", Allow: []string{"submit"}, PerChat: true}
	s, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h, err := s.Handler(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 100)
	ready := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		h.ServeHTTP(w, r)
	})
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, ready) }()
	endpoint := "http://" + ln.Addr().String() + "/mcp"
	resp, err := http.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatal(resp.Status)
	}
	makeAgent := func() testAgent {
		t.Helper()
		tr := &mcp.StreamableClientTransport{Endpoint: endpoint,
			HTTPClient:           &http.Client{Transport: bearer{testSecret, http.DefaultTransport}, Timeout: 7 * time.Second},
			DisableStandaloneSSE: true, MaxRetries: -1}
		a := agentAt(t, s, tr)
		a.chat = strings.Repeat("d", 64)
		return a
	}
	a := makeAgent()
	task := a.send("post-42", "Save notes")
	var page store.EventPage
	a.call("events", args{"task_id": task}, &page)
	if page.Cursor < 1 {
		t.Fatal(page)
	}
	if err := a.client.Close(); err != nil {
		t.Fatal(err)
	}
	a = makeAgent()
	if again := a.send("post-42", "Save notes"); again != task {
		t.Fatal("duplicate submission after reconnect")
	}
	other := a
	other.chat = strings.Repeat("e", 64)
	other.reject("task", args{"task_id": task})
	a.call("events", args{"task_id": task, "after": page.Cursor}, &page)
	if len(page.Events) != 0 {
		t.Fatal(page)
	}
	for len(started) > 0 {
		<-started
	}
	waiting := make(chan error, 1)
	go func() {
		_, err := a.do(t.Context(), "events", args{"task_id": task, "after": page.Cursor, "wait_seconds": 25})
		waiting <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no long poll")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not stop server")
	}
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("did not end pending call")
	}
	if resp, err := http.Get(endpoint); err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		t.Fatal("server still listening")
	}
}
