package gitx

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
)

// RevisionRange is the pair of revisions actually shown in the task's
// diff. A merge may have landed on a newer base than its work started on.
type RevisionRange struct{ Base, Commit string }
type PathList struct {
	Files      []string
	Incomplete bool
}

func objectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

// ChangedPaths uses two local Git processes per batch, even with many
// unrelated tasks. Missing revisions are normal after repository cleanup.
// They affect only their own records. Never trigger a partial-clone fetch
// when someone opens project history.
func ChangedPaths(ctx context.Context, repo string, ranges []RevisionRange) map[RevisionRange]PathList {
	found := map[RevisionRange]PathList{}
	var pending []RevisionRange
	for _, pair := range ranges {
		if _, ok := found[pair]; ok {
			continue
		}
		found[pair] = PathList{Incomplete: true}
		if objectID(pair.Base) && objectID(pair.Commit) && len(pair.Base) == len(pair.Commit) {
			pending = append(pending, pair)
		}
	}
	for len(pending) > 0 && ctx.Err() == nil {
		n := min(len(pending), 512)
		inspectPaths(ctx, repo, pending[:n], found)
		pending = pending[n:]
	}
	return found
}

func inspectPaths(ctx context.Context, repo string, ranges []RevisionRange, found map[RevisionRange]PathList) {
	env := append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	var input strings.Builder
	requested := map[string]bool{}
	for _, pair := range ranges {
		for _, id := range []string{pair.Base, pair.Commit} {
			if !requested[id] {
				input.WriteString(id + "\n")
				requested[id] = true
			}
		}
	}
	check := exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	check.Env = env
	check.Stdin = strings.NewReader(input.String())
	raw, err := check.Output()
	if err != nil {
		return
	}
	commits := map[string]bool{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if id, ok := strings.CutSuffix(line, " commit"); ok && requested[id] {
			commits[id] = true
		}
	}
	input.Reset()
	valid := map[string]RevisionRange{}
	for _, pair := range ranges {
		if commits[pair.Commit] && commits[pair.Base] {
			key := pair.Commit + " " + pair.Base
			valid[key] = pair
			input.WriteString(key + "\n")
		}
	}
	if input.Len() == 0 {
		return
	}
	// diff-tree treats the following commit as the explicit comparison
	// parent. Verify both IDs on each record before assigning paths.
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "diff-tree", "--stdin", "-r", "--no-color", "-z", "--name-status", "--no-ext-diff", "--no-textconv", "--no-renames", "--always", "--format=%H %P")
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input.String())
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	const maxBytes = 16 << 20
	data, err := io.ReadAll(io.LimitReader(pipe, maxBytes+1))
	pipe.Close()
	if waitErr := cmd.Wait(); err != nil || waitErr != nil || len(data) > maxBytes {
		return
	}
	records := map[RevisionRange]PathList{}
	var pair RevisionRange
	wantName := false
	for field := range strings.SplitSeq(string(data), "\x00") {
		if wantName {
			if field == "" {
				return
			}
			item := records[pair]
			if len(item.Files) < 1000 {
				item.Files = append(item.Files, field)
			} else {
				item.Incomplete = true
			}
			records[pair] = item
			wantName = false
			continue
		}
		if field == "" {
			continue
		}
		if key, ok := valid[field]; ok {
			pair = key
			records[pair] = PathList{}
			continue
		}
		if status := strings.TrimPrefix(field, "\n"); len(status) != 1 || !strings.Contains("ADMTUXB", status) || pair.Commit == "" {
			return
		}
		wantName = true
	}
	if wantName {
		return
	}
	for key, value := range records {
		found[key] = value
	}
}
