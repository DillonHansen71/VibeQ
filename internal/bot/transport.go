package bot

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxMessage = 1 << 20

func (s *Server) Stdio(ctx context.Context) error {
	return s.MCP.Run(ctx, &mcp.StdioTransport{MaxLineLength: maxMessage})
}

func Listen(address string) (net.Listener, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" {
		return nil, errors.New("use a loopback address such as 127.0.0.1:8214")
	}
	return net.Listen("tcp", addr.String())
}

// Bot endpoints accept native clients only. A remote owner can put their
// own authenticated TLS gateway in front of the loopback listener.
func (s *Server) Handler(token string) (http.Handler, error) {
	if len(token) < 32 || len(token) > 512 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) != -1 {
		return nil, errors.New("set VIBEQ_MCP_TOKEN to a random secret of 32–512 printable characters without spaces")
	}
	return s.authenticated(sha256.Sum256([]byte(token))), nil
}

func (s *Server) authenticated(expected [32]byte) http.Handler {
	sdk := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.MCP }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, MaxRequestBodyBytes: maxMessage,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != "/mcp" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		ip, err := netip.ParseAddr(host)
		if (host != "localhost" && (err != nil || !ip.IsLoopback())) || len(r.Header.Values("Origin")) != 0 {
			http.Error(w, "This endpoint accepts native clients on loopback only.", http.StatusForbidden)
			return
		}
		parts := r.Header.Values("Authorization")
		scheme, provided, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(provided))
		if len(parts) != 1 || !ok || !strings.EqualFold(scheme, "bearer") || subtle.ConstantTimeCompare(expected[:], got[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="VibeQ"`)
			http.Error(w, "A valid connection token is required.", http.StatusUnauthorized)
			return
		}
		if r.ContentLength > maxMessage {
			http.Error(w, "The request is too large.", http.StatusRequestEntityTooLarge)
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del("Authorization")
		sdk.ServeHTTP(w, r)
	})
}

func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		return errors.New("VibeQ accepts loopback listeners only")
	}
	server := &http.Server{Handler: h, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 32 << 10}
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			server.Close()
		case <-stopped:
		}
	}()
	err := server.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return err
}
