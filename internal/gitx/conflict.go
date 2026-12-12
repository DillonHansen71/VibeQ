package gitx

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Conflict contains only paths that Git actually left unresolved.
// Empty picks, permission errors and other failures cannot authorize editing.
type Conflict struct{ Paths []string }

func (c *Conflict) Error() string {
	show := c.Paths[:min(len(c.Paths), 8)]
	message := fmt.Sprintf("merge conflict in %q", show)
	if len(show) < len(c.Paths) {
		message += fmt.Sprintf(" and %d more files", len(c.Paths)-len(show))
	}
	return message
}
func (c *Conflict) Unwrap() error { return ErrConflict }

func UnmergedFiles(wt string) ([]string, error) {
	out, err := git(wt, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--diff-filter=U", "-z", "--").Output()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// OverlapHistory follows the branch's first-parent history, including
// changes between the task's base and the current tip. Unrelated commits
// to other files should not hide the earlier request that caused a conflict.
func OverlapHistory(repo, base, tip string, files []string) ([]string, bool, error) {
	const maxFiles, maxChanges = 80, 12
	if len(files) == 0 || !localObject.MatchString(base) || !localObject.MatchString(tip) {
		return nil, false, errors.New("no conflict history for this change")
	}
	args := []string{"--literal-pathspecs", "log", "--first-parent", "--no-show-signature", "--format=%H", "--max-count=13", base + ".." + tip, "--"}
	truncated := len(files) > maxFiles
	used := 0
	for _, file := range files[:min(maxFiles, len(files))] {
		used += len(file)
		if used > 32<<10 {
			truncated = true
			break
		}
		args = append(args, file)
	}
	out, err := git(repo, args...).Output()
	if err != nil {
		return nil, false, errors.New("could not read the changes that touched these files")
	}
	ids := strings.Fields(string(out))
	if len(ids) > maxChanges {
		truncated = true
		ids = ids[:maxChanges]
	}
	for _, id := range ids {
		if !localObject.MatchString(id) {
			return nil, false, errors.New("invalid conflict history")
		}
	}
	return ids, truncated, nil
}

var localObject = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func PinResolution(repo, request, commit string) error {
	if !reviewID.MatchString(request) || !localObject.MatchString(commit) {
		return errors.New("invalid repair revision")
	}
	_, err := run(git(repo, "update-ref", "refs/vibeq/fixes/"+request+"/"+commit, commit))
	return err
}

// The candidate must describe one reviewed change on this exact branch
// tip. The no-op case is possible when someone already applied the edit.
func VerifyResolution(repo, tip, resolution string) error {
	if !localObject.MatchString(tip) || !localObject.MatchString(resolution) {
		return errors.New("invalid repair revision")
	}
	if resolution == tip {
		return nil
	}
	parents, err := run(git(repo, "show", "--no-show-signature", "-s", "--format=%P", resolution))
	if err != nil || parents != tip {
		return errors.New("the repair is no longer based directly on the reviewed version")
	}
	return CheckConflictResolution(repo, tip, resolution)
}
