// Package update checks the VibeQ source repository and installs a pinned revision.
package update

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const Repository = "https://github.com/DillonHansen71/VibeQ.git"

// Set at link time by the updater. Ordinary builds use Go's VCS build info.
var installVersion string

type Version struct {
	Name     string
	Revision string
	Dirty    bool
}

func Current() Version {
	v := Version{Name: "dev"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				v.Revision = s.Value
			case "vcs.modified":
				v.Dirty = s.Value == "true"
			}
		}
		if semver.IsValid(info.Main.Version) {
			v.Name = info.Main.Version
		}
	}
	if installVersion != "" {
		v.Name = installVersion
	}
	return v
}

func (v Version) String() string {
	label := v.Name
	if v.Revision != "" {
		label += " (" + v.Revision[:min(12, len(v.Revision))] + ")"
	}
	if v.Dirty {
		label += " [modified]"
	}
	return label
}

func (v Version) Channel() string {
	if v.Name == "main" {
		return "main"
	}
	return "stable"
}

type Release struct {
	Name, Revision, Ref string
}

func (r Release) Available(v Version) bool {
	if r.Name == "" {
		return false
	}
	if r.Name == "main" {
		return v.Name != "main" || r.Revision != v.Revision || v.Dirty
	}
	if semver.IsValid(v.Name) {
		return semver.Compare(r.Name, v.Name) > 0
	}
	return v.Name == "main" || v.Dirty || v.Revision != r.Revision
}

func Check(ctx context.Context, channel string) (Release, error) {
	args := []string{"ls-remote"}
	switch channel {
	case "stable":
		args = append(args, "--tags", Repository, "refs/tags/v*")
	case "main":
		args = append(args, Repository, "refs/heads/main")
	default:
		return Release{}, fmt.Errorf("unknown update channel %q (use stable or main)", channel)
	}
	out, err := command(ctx, "/", "git", args...).CombinedOutput()
	if err != nil {
		return Release{}, fmt.Errorf("check GitHub: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return selectRelease(string(out), channel)
}

func selectRelease(refs, channel string) (Release, error) {
	revisions := make(map[string]string)
	var best Release
	for line := range strings.SplitSeq(refs, "\n") {
		hash, ref, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		revisions[ref] = hash
		if channel == "main" && ref == "refs/heads/main" {
			return Release{"main", hash, ref}, nil
		}
		name, tag := strings.CutPrefix(ref, "refs/tags/")
		if channel == "stable" && tag && semver.IsValid(name) && semver.Canonical(name) == name &&
			semver.Prerelease(name) == "" && semver.Compare(name, best.Name) > 0 {
			best = Release{name, hash, ref}
		}
	}
	if channel == "main" {
		return Release{}, fmt.Errorf("GitHub returned no main branch")
	}
	// Annotated tags advertise both their tag object and the peeled commit.
	if peeled := revisions[best.Ref+"^{}"]; peeled != "" {
		best.Revision = peeled
	}
	return best, nil
}

func command(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = cmd.Environ()
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GOWORK=off")
	cmd.Env = removeRepoEnv(cmd.Env)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func removeRepoEnv(env []string) []string {
	kept := env[:0]
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE":
			continue
		}
		kept = append(kept, pair)
	}
	return kept
}

// StartupNotice runs once per interactive launch. Network failures are silent.
func StartupNotice() string {
	if os.Getenv("VIBEQ_NO_UPDATE_CHECK") == "1" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	current := Current()
	release, err := Check(ctx, current.Channel())
	if err != nil || !release.Available(current) {
		return ""
	}
	if current.Name == "dev" {
		return fmt.Sprintf("Stable release: %s · run vibeq update to install", release.Name)
	}
	return fmt.Sprintf("Update available: %s · run vibeq update", release.Name)
}
