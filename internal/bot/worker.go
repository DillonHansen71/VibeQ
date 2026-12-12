package bot

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"time"

	"vibeq/internal/userstate"
)

type listenerStatus struct {
	Version string    `json:"version"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
}

func (p Profile) ListenerStatus(repo string) string {
	if p.Kind != GrokBot || !p.Enabled {
		return "Off"
	}
	var status listenerStatus
	dir, err := profileDir(repo)
	if err == nil {
		data, err := os.ReadFile(filepath.Join(dir, "listener.json"))
		if err == nil && json.Unmarshal(data, &status) == nil && status.Version == p.Version && time.Since(status.Time) < 20*time.Second {
			return status.Message
		}
	}
	return "Waiting for the project worker"
}

func setStatus(repo string, p Profile, message string) {
	dir, err := profileDir(repo)
	if err == nil {
		_ = userstate.Write(dir, "listener.json", listenerStatus{Version: p.Version, Message: message, Time: time.Now().UTC()})
	}
}

type service struct {
	server *Server
	stop   context.CancelFunc
	ended  chan error
}

func (s *service) close() {
	if s == nil {
		return
	}
	s.stop()
	<-s.ended
	s.server.Close()
}

func startService(ctx context.Context, repo string, p Profile) (*service, string) {
	hash, err := p.hash()
	if err != nil {
		return nil, "Replace the connection key"
	}
	s, err := OpenProfile(repo, p)
	if err != nil {
		return nil, "Review the selected branch and project settings"
	}
	ln, err := Listen(p.Address())
	if err != nil {
		s.Close()
		return nil, "Port unavailable · Choose another port"
	}
	sub, stop := context.WithCancel(ctx)
	service := &service{server: s, stop: stop, ended: make(chan error, 1)}
	go func(ln net.Listener) {
		defer close(service.ended)
		service.ended <- Serve(sub, ln, s.authenticated(hash))
	}(ln)
	return service, "Listening on this computer"
}

// RunManaged follows only the user's private, explicitly enabled Grok Bot
// profile. Its listener runs beside the worker, never in an assistant's
// checkout. A connector failure leaves the project queue running.
func RunManaged(ctx context.Context, repo string) {
	runManaged(ctx, repo, time.Second)
}

func runManaged(ctx context.Context, repo string, period time.Duration) {
	tick := time.NewTicker(period)
	defer tick.Stop()
	var current Profile
	var active *service
	var reported, retry time.Time
	var message string
	defer func() {
		active.close()
		if current.Enabled {
			setStatus(repo, current, "Worker stopped")
		}
	}()
	for {
		p, err := ReadProfile(repo, GrokBot)
		if err != nil || !p.Enabled {
			if active != nil {
				active.close()
				active = nil
			}
			current = Profile{}
		} else {
			if p.Version != current.Version {
				active.close()
				active = nil
				current = p
				retry, reported = time.Time{}, time.Time{}
			}
			if active != nil {
				select {
				case <-active.ended:
					active.close()
					active = nil
					message = "Connection stopped · Retrying"
					retry = time.Now().Add(5 * time.Second)
					reported = time.Time{}
				default:
				}
			}
			if active == nil && !time.Now().Before(retry) {
				active, message = startService(ctx, repo, p)
				retry = time.Now().Add(5 * time.Second)
				reported = time.Time{}
			}
			if time.Since(reported) >= 5*time.Second {
				setStatus(repo, p, message)
				reported = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
