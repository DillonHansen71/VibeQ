// Package gitx is the git boundary for vibeQ.
// Commands that change a worktree refuse paths outside .vibeq/worktrees.
package gitx

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vibeq/internal/paths"
)

var (
	ErrTipMoved = errors.New("target tip moved")
	ErrConflict = errors.New("merge conflict")
)

type Checkout struct {
	Path      string
	Dirty     bool
	Porcelain string
}

func Top(dir string) (string, error) {
	out, err := run(gitBare(dir, "rev-parse", "--show-toplevel"))
	if err != nil {
		return "", fmt.Errorf("not a git repository: %w", err)
	}
	return out, nil
}

func Branches(repo string) ([]string, error) {
	out, err := run(git(repo, "for-each-ref", "--format=%(refname:short)", "refs/heads"))
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

func CurrentBranch(repo string) (string, error) {
	out, err := run(git(repo, "symbolic-ref", "--short", "HEAD"))
	if err != nil {
		return "", fmt.Errorf("detached HEAD")
	}
	return out, nil
}

func BranchExists(repo, branch string) error {
	_, err := RevParse(repo, "refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("branch %s does not exist", branch)
	}
	return nil
}

func RevParse(repo, rev string) (string, error) {
	return run(git(repo, "rev-parse", "--verify", rev))
}

func Head(worktree string) (string, error) {
	return RevParse(worktree, "HEAD")
}

func FirstParent(repo, commit string) (string, error) {
	return RevParse(repo, commit+"^1")
}

func IsAncestor(repo, ancestor, descendant string) (bool, error) {
	if ancestor == descendant {
		return true, nil
	}
	cmd := git(repo, "merge-base", "--is-ancestor", ancestor, descendant)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("merge-base --is-ancestor: %w (%s)", err, strings.TrimSpace(string(out)))
}

func Dirty(worktree string) (bool, error) {
	out, err := run(git(worktree, "status", "--porcelain=v1"))
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// BranchCheckouts returns every worktree that has branch checked out.
// Detached vibeQ worktrees are not included.
func BranchCheckouts(repo, branch string) ([]Checkout, error) {
	out, err := run(git(repo, "worktree", "list", "--porcelain"))
	if err != nil {
		return nil, err
	}
	want := "refs/heads/" + branch
	var result []Checkout
	var path, ref string
	flush := func() {
		if path != "" && ref == want {
			porcelain, dirty, perr := statusPorcelain(path)
			if perr != nil {
				porcelain = perr.Error()
			}
			result = append(result, Checkout{Path: path, Dirty: dirty, Porcelain: porcelain})
		}
		path, ref = "", ""
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			ref = strings.TrimPrefix(line, "branch ")
		}
	}
	flush()
	return result, nil
}

func statusPorcelain(worktree string) (string, bool, error) {
	out, err := run(git(worktree, "status", "--porcelain=v1"))
	if err != nil {
		return "", false, err
	}
	return out, out != "", nil
}

// EnsureDetached creates or resets a vibeQ worktree at commit.
// reset and clean run only after the path is checked to live under .vibeq/worktrees.
func EnsureDetached(repo, worktree, commit string) error {
	if err := assertOurs(repo, worktree); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(worktree), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(worktree, ".git")); err == nil {
		if _, err := run(git(worktree, "reset", "--hard", commit)); err != nil {
			return err
		}
		_, err = run(git(worktree, "clean", "-fd"))
		return err
	}
	_, _ = run(git(repo, "worktree", "remove", "--force", worktree))
	_ = os.RemoveAll(worktree)
	_, _ = run(git(repo, "worktree", "prune"))
	_, err := run(git(repo, "worktree", "add", "--detach", "--", worktree, commit))
	return err
}

func CommitAll(worktree, message string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to commit in %s", worktree)
	}
	if _, err := run(git(worktree, "add", "-A")); err != nil {
		return err
	}
	_, err := run(git(worktree, "commit", "-m", message))
	return err
}

func CherryPick(worktree, commit string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to cherry-pick in %s", worktree)
	}
	_, err := run(git(worktree, "cherry-pick", "--no-edit", commit))
	return err
}

func CherryPickAbort(worktree string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to abort cherry-pick in %s", worktree)
	}
	_, err := run(git(worktree, "cherry-pick", "--abort"))
	return err
}

// PrepareLanding returns a commit whose first parent is expected and whose
// tree contains the candidate's changes. When the candidate already has that
// parent, the candidate itself is the landing commit.
func PrepareLanding(repo, candidate, expected, mergeWorktree string) (string, error) {
	parent, err := FirstParent(repo, candidate)
	if err != nil {
		return "", err
	}
	if parent == expected {
		return candidate, nil
	}
	if err := EnsureDetached(repo, mergeWorktree, expected); err != nil {
		return "", err
	}
	if err := CherryPick(mergeWorktree, candidate); err != nil {
		_ = CherryPickAbort(mergeWorktree)
		return "", fmt.Errorf("%w: %v", ErrConflict, err)
	}
	return Head(mergeWorktree)
}

// NudgeBranch adds a commit with the same tree as the current tip and moves
// the branch to it only if the tip has not changed.
func NudgeBranch(repo, branch, message string) error {
	ref := "refs/heads/" + branch
	tip, err := RevParse(repo, ref)
	if err != nil {
		return err
	}
	tree, err := run(git(repo, "rev-parse", tip+"^{tree}"))
	if err != nil {
		return err
	}
	commit, err := run(git(repo, "commit-tree", tree, "-p", tip, "-m", message))
	if err != nil {
		return err
	}
	return UpdateRefCAS(repo, branch, commit, tip)
}

// FetchBranch updates destRef from url's branch. destRef is a full ref such as refs/remotes/vibeq/main.
func FetchBranch(repo, url, branch, destRef string) error {
	_, err := run(git(repo, "fetch", "--no-tags", url, "+refs/heads/"+branch+":"+destRef))
	return err
}

// PushBranch publishes branch to the same branch name at url.
func PushBranch(repo, url, branch string) error {
	_, err := run(git(repo, "push", url, "refs/heads/"+branch+":refs/heads/"+branch))
	return err
}

// UpdateRefCAS moves branch only when its current tip is still old.
func UpdateRefCAS(repo, branch, next, old string) error {
	ref := "refs/heads/" + branch
	_, err := run(git(repo, "update-ref", ref, next, old))
	if err == nil {
		return nil
	}
	tip, terr := RevParse(repo, ref)
	if terr == nil && tip != old {
		return ErrTipMoved
	}
	return err
}

func RemoveWorktree(repo, worktree string) error {
	if err := assertOurs(repo, worktree); err != nil {
		return err
	}
	_, err := run(git(repo, "worktree", "remove", "--force", worktree))
	if err != nil {
		if rmErr := os.RemoveAll(worktree); rmErr != nil {
			return err
		}
		_, _ = run(git(repo, "worktree", "prune"))
	}
	return nil
}

func assertOurs(repo, worktree string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to modify %s", worktree)
	}
	root, err := filepath.Abs(paths.Worktrees(repo))
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(worktree)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("refusing to modify %s", worktree)
	}
	return nil
}

func underWorktrees(worktree string) bool {
	abs, err := filepath.Abs(worktree)
	if err != nil {
		return false
	}
	return strings.Contains(abs, string(os.PathSeparator)+".vibeq"+string(os.PathSeparator)+"worktrees"+string(os.PathSeparator))
}

// hooksDir is the empty hooks directory in the main repo, never inside a task worktree.
func hooksDir(dir string) string {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--git-common-dir")
	out, err := cmd.Output()
	if err != nil {
		return filepath.Join(dir, ".vibeq", "hooks")
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	return filepath.Join(filepath.Dir(common), ".vibeq", "hooks")
}

func git(dir string, args ...string) *exec.Cmd {
	hooks := hooksDir(dir)
	_ = os.MkdirAll(hooks, 0o755)
	all := append([]string{
		"-C", dir,
		"-c", "user.name=vibeQ",
		"-c", "user.email=vibeq@local",
		"-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=" + hooks,
	}, args...)
	cmd := exec.Command("git", all...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=vibeQ",
		"GIT_AUTHOR_EMAIL=vibeq@local",
		"GIT_COMMITTER_NAME=vibeQ",
		"GIT_COMMITTER_EMAIL=vibeq@local",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_EDITOR=true",
	)
	return cmd
}

func gitBare(repo string, args ...string) *exec.Cmd {
	all := append([]string{"-C", repo}, args...)
	return exec.Command("git", all...)
}

func run(cmd *exec.Cmd) (string, error) {
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("%s: %w (%s)", strings.Join(cmd.Args, " "), err, s)
	}
	return s, nil
}
