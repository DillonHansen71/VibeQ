package gitx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ExcludeLocally appends one exact rule to Git's local exclude file. Use
// Git's location even in a linked worktree, where --absolute-git-dir
// points to a different directory. Never rewrite the user's other rules.
func ExcludeLocally(repo, rule string) error {
	if rule == "" || strings.ContainsAny(rule, "\r\n\x00") {
		return errors.New("invalid local exclude pattern")
	}
	path, err := run(gitBare(repo, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude"))
	if err != nil {
		return err
	}
	if !filepath.IsAbs(path) {
		return errors.New("could not locate Git's local exclude file")
	}
	alreadyExcluded := func(data []byte) bool {
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.TrimSuffix(line, "\r") == rule {
				return true
			}
		}
		return false
	}
	if data, err := os.ReadFile(path); err == nil && alreadyExcluded(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if alreadyExcluded(data) {
		return nil
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		rule = "\n" + rule
	}
	_, err = f.WriteString(rule + "\n")
	return err
}
