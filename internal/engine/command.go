package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// A worker can stop with several shells and assistants still using private
// worktrees. Stop each job's process group before a new worker can resume it.
func harnessCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	return cmd
}
