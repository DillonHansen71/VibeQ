// Package alerts delivers opt-in, count-only desktop notifications from
// the project worker. It never includes task or project text.
package alerts

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type summary struct {
	decisions, finished int
}

func (s summary) message() string {
	var parts []string
	switch s.decisions {
	case 0:
	case 1:
		parts = append(parts, "1 decision waiting")
	default:
		parts = append(parts, fmt.Sprintf("%d decisions waiting", s.decisions))
	}
	switch s.finished {
	case 0:
	case 1:
		parts = append(parts, "1 request finished")
	default:
		parts = append(parts, fmt.Sprintf("%d requests finished", s.finished))
	}
	return strings.Join(parts, " · ") + "\nOpen /recap in VibeQ."
}

func command(platform, message string) (string, []string, error) {
	switch platform {
	case "linux":
		return "notify-send", []string{"--app-name=VibeQ", "VibeQ", message}, nil
	case "darwin":
		// Fixed program, with the notification passed as an argument.
		return "/usr/bin/osascript", []string{"-e", `on run argv
 display notification (item 1 of argv) with title "VibeQ"
end run`, message}, nil
	default:
		return "", nil, errors.New("desktop alerts are available on Linux and macOS. Use /recap here")
	}
}

func send(ctx context.Context, message string) error {
	name, args, err := command(runtime.GOOS, message)
	if err != nil {
		return err
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("desktop alerts need %s on the worker computer", name)
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return errors.New("could not deliver an alert. Check the worker's desktop session and notification settings")
	}
	return nil
}

// Test shows a single sample only when explicitly requested in settings.
func Test(ctx context.Context) error {
	return send(ctx, "Test alert · VibeQ can reach this desktop.")
}
