// Package userstate keeps per-project choices that can enable external
// effects in the owner's configuration directory outside the checkout.
package userstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func Dir(repo, section string) (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(base) || !filepath.IsLocal(section) {
		return "", errors.New("choose a location for private VibeQ settings")
	}
	root, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte("\x00" + root + "\x00"))
	dir := filepath.Join(base, "vibeq", section, hex.EncodeToString(key[:]))
	// Check existing symlinks too, including a config directory pointing
	// into the checkout before VibeQ has created its own files.
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	here := dir
	for {
		real, err := filepath.EvalSymlinks(here)
		if err == nil {
			if real == realRoot || strings.HasPrefix(real, realRoot+string(filepath.Separator)) {
				return "", errors.New("keep private VibeQ settings outside the project")
			}
			break
		}
		if !os.IsNotExist(err) || here == filepath.Dir(here) {
			return "", err
		}
		here = filepath.Dir(here)
	}
	if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return "", errors.New("keep private VibeQ settings outside the project")
	}
	return dir, nil
}

// Lock creates a private directory on first save. Close the returned
// file to release the lock after rereading, validating and saving.
func Lock(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("make the settings directory private before saving")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "settings.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

func Write(dir, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
