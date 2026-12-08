package update

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseSelection(t *testing.T) {
	refs := "commit\trefs/tags/v2.10.0^{}\nold\trefs/tags/v2.9.9\ntag\trefs/tags/v2.10.0\n" +
		"beta\trefs/tags/v3.0.0-beta.1\nshort\trefs/tags/v9\nmainrev\trefs/heads/main\n"
	r, err := selectRelease(refs, "stable")
	if err != nil || r != (Release{"v2.10.0", "commit", "refs/tags/v2.10.0"}) {
		t.Fatalf("stable release = %+v, %v", r, err)
	}
	for _, tc := range []struct {
		current Version
		want    bool
	}{
		{Version{Name: "v2.9.9"}, true}, {Version{Name: r.Name}, false},
		{Version{Name: "v3.0.0"}, false}, {Version{Name: "dev", Revision: "commit"}, false},
		{Version{Name: "dev"}, true},
	} {
		if got := r.Available(tc.current); got != tc.want {
			t.Errorf("available from %+v = %v", tc.current, got)
		}
	}
	r, err = selectRelease(refs, "main")
	if err != nil || r.Revision != "mainrev" || r.Available(Version{Name: "main", Revision: "mainrev"}) ||
		!r.Available(Version{Name: "main", Revision: "older"}) {
		t.Fatalf("main release = %+v, %v", r, err)
	}
	if none, err := selectRelease("", "stable"); err != nil || none.Name != "" {
		t.Fatalf("untagged remote: %+v, %v", none, err)
	}
}

func TestInstallPinnedSource(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@local"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %s: %v", args[0], out, err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, body string) {
		t.Helper()
		path = filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--quiet", "-b", "main")
	write("go.mod", "module vibeq\n\ngo 1.24\n")
	write("internal/update/version.go", `package update
var installVersion string
func Name() string { return installVersion }`)
	write("cmd/vibeq/main.go", `package main
import ("fmt"; "runtime/debug"; "vibeq/internal/update")
func main() {
 info, _ := debug.ReadBuildInfo()
 for _, s := range info.Settings {
  if s.Key == "vcs.revision" { fmt.Printf("vibeq %s (%.12s)\n", update.Name(), s.Value) }
 }
}`)
	git("add", ".")
	git("commit", "-qm", "release")
	git("tag", "-a", "v0.1.0", "-m", "first release")
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git("config", "--file", cfg, "url."+repo+".insteadOf", Repository)
	ctx := context.Background()
	release, err := Check(ctx, "stable")
	if err != nil || release.Revision != git("rev-parse", "HEAD") {
		t.Fatalf("check: %+v, %v", release, err)
	}
	t.Setenv("VIBEQ_NO_UPDATE_CHECK", "1")
	if msg := StartupNotice(); msg != "" {
		t.Fatal(msg)
	}
	target := filepath.Join(t.TempDir(), "vibeq")
	if err := os.WriteFile(target, []byte("previous"), 0755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := Install(ctx, release, target, before, &log); err != nil {
		t.Fatalf("install: %v\n%s", err, log.String())
	}
	out, err := exec.Command(target, "version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "vibeq v0.1.0 ("+release.Revision[:12]+")" {
		t.Fatalf("installed version: %q, %v", out, err)
	}
	original, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := Install(ctx, release, target, before, &log); err == nil || !strings.Contains(err.Error(), "changed during") {
		t.Fatalf("expected stale updater to preserve the replacement, got %v", err)
	}
	write("cmd/vibeq/bad_test.go", "package main\nimport \"testing\"\nfunc TestBad(t *testing.T) { t.Fatal(\"broken release\") }\n")
	git("add", ".")
	git("commit", "-qm", "broken tests")
	git("tag", "-f", "v0.1.0")
	if err := Install(ctx, release, target, original, &log); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("expected moved-tag rejection, got %v", err)
	}
	broken, err := Check(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := Install(ctx, broken, target, original, &log); err == nil || !strings.Contains(log.String(), "broken release") {
		t.Fatalf("expected test failure: %v\n%s", err, log.String())
	}
	after, err := os.Stat(target)
	if err != nil || !os.SameFile(original, after) {
		t.Fatal("failed update replaced the executable")
	}
}
