package userstate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPrivateSettingsRejectCheckoutAndSymlinks(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG specific settings")
	}
	repo := t.TempDir()
	for _, unsafe := range []string{repo, filepath.Join(repo, "inside"), filepath.Join(repo, "inside", "nested")} {
		t.Setenv("XDG_CONFIG_HOME", unsafe)
		if _, err := Dir(repo, "alerts"); err == nil {
			t.Fatal("accepted", unsafe)
		}
	}
	config := filepath.Join(t.TempDir(), "points-to-project")
	if err := os.Symlink(repo, config); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", config)
	if _, err := Dir(repo, "bots"); err == nil {
		t.Fatal("accepted alias")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := Dir(repo, "../../unrelated"); err == nil {
		t.Fatal("nonlocal section")
	}
	dir, err := Dir(repo, "alerts")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if lock, err := Lock(dir); err == nil {
		lock.Close()
		t.Fatal("nonprivate directory")
	}
}
