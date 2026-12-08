package update

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
)

func Executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// Install fetches and verifies the commit selected by Check. A failed fetch,
// test or build leaves the existing executable in place.
func Install(ctx context.Context, release Release, target string, original os.FileInfo, log io.Writer) error {
	dir := filepath.Dir(target)
	if isGoTempBinary(target) {
		return fmt.Errorf("install a persistent executable with go install ./cmd/vibeq, then run that binary's update command")
	}
	source, err := os.MkdirTemp("", "vibeq-source-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(source)
	// Stage on the target's filesystem so rename is atomic.
	stage, err := os.MkdirTemp(dir, ".vibeq-update-*")
	if err != nil {
		return fmt.Errorf("stage update next to %s: %w", target, err)
	}
	defer os.RemoveAll(stage)
	run := func(cmd *exec.Cmd) error {
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", cmd.Args[0], err)
		}
		return nil
	}
	if err := run(command(ctx, source, "git", "init", "--quiet")); err != nil {
		return err
	}
	if err := run(command(ctx, source, "git", "fetch", "--quiet", "--no-tags", "--depth=1", Repository, release.Ref)); err != nil {
		return err
	}
	hash, err := command(ctx, source, "git", "rev-parse", "--verify", "FETCH_HEAD^{commit}").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(hash)) != release.Revision {
		return fmt.Errorf("%s moved during the update; run vibeq update again", release.Name)
	}
	if err := run(command(ctx, source, "git", "checkout", "--quiet", "--detach", release.Revision)); err != nil {
		return err
	}
	build := func(args ...string) *exec.Cmd {
		cmd := command(ctx, source, "go", args...)
		cmd.Env = append(cmd.Env, "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOFLAGS=")
		return cmd
	}
	fmt.Fprintf(log, "Testing %s at %.12s\n", release.Name, release.Revision)
	if err := run(build("test", "-mod=readonly", "./...")); err != nil {
		return err
	}
	binary := filepath.Join(stage, "vibeq")
	if err := run(build("build", "-mod=readonly", "-buildvcs=true", "-trimpath", "-ldflags",
		"-X vibeq/internal/update.installVersion="+release.Name, "-o", binary, "./cmd/vibeq")); err != nil {
		return err
	}
	expected := "vibeq " + (Version{Name: release.Name, Revision: release.Revision}).String()
	out, err := command(ctx, source, binary, "version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != expected {
		return fmt.Errorf("built executable failed its version check (expected %s, got %q)", expected, strings.TrimSpace(string(out)))
	}
	// Serialize the identity check and rename across simultaneous updaters.
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	current, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !os.SameFile(current, original) {
		return fmt.Errorf("%s changed during the build; check its version and try again", target)
	}
	if err := os.Chmod(binary, original.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(binary, target)
}

// go run may execute either its temporary link output or its cached executable.
var goRunPath = regexp.MustCompile(`(^|/)(go-build[0-9]+/b[0-9]+/exe|[0-9a-f]{2}/[0-9a-f]{64}-d)/[^/]+$`)

func isGoTempBinary(path string) bool { return goRunPath.MatchString(filepath.ToSlash(path)) }
