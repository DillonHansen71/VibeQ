// Package gitx is the git boundary for vibeQ.
// Work and rework use private worktrees. Landing can fast-forward a clean target checkout.
package gitx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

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

// BranchHeads reads all local tips at once. Use full ref names because
// Git can qualify a short branch name when a tag has the same name.
func BranchHeads(repo string) (map[string]string, error) {
	out, err := run(git(repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"))
	if err != nil {
		return nil, err
	}
	heads := make(map[string]string)
	for row := range strings.SplitSeq(out, "\n") {
		if ref, hash, ok := strings.Cut(row, " "); ok {
			heads[strings.TrimPrefix(ref, "refs/heads/")] = hash
		}
	}
	return heads, nil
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

// VerifyCheckout checks both the revision and tracked contents in one
// porcelain read. Builds may create untracked reports or binaries. A
// reviewer is expected to leave even untracked files alone.
func VerifyCheckout(worktree, expected string, allowGenerated bool) error {
	mode := "--untracked-files=normal"
	if allowGenerated {
		mode = "--untracked-files=no"
	}
	status, err := run(git(worktree, "status", "--porcelain=v2", "--branch", mode))
	if err != nil {
		return err
	}
	var correct, detached bool
	for _, line := range strings.Split(status, "\n") {
		switch {
		case line == "# branch.oid "+expected:
			correct = true
		case line == "# branch.head (detached)":
			detached = true
		case !strings.HasPrefix(line, "# "):
			return errors.New("the files changed during verification")
		}
	}
	if !correct || !detached {
		return errors.New("the checkout changed during verification")
	}
	return nil
}

// BranchCheckouts returns every worktree that has branch checked out.
// Detached vibeQ worktrees are not included.
func BranchCheckouts(repo, branch string) ([]Checkout, error) {
	paths, err := BranchCheckoutPaths(repo, branch)
	if err != nil {
		return nil, err
	}
	var result []Checkout
	for _, path := range paths {
		porcelain, dirty, err := statusPorcelain(path)
		if err != nil {
			return nil, err
		}
		if !dirty {
			dir, err := run(gitBare(path, "rev-parse", "--absolute-git-dir"))
			if err != nil {
				return nil, err
			}
			for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_START", "rebase-merge", "rebase-apply", "sequencer", "index.lock"} {
				_, err := os.Stat(filepath.Join(dir, marker))
				if err == nil {
					porcelain = "Git operation in progress (" + marker + ")"
					dirty = true
					break
				}
				if !os.IsNotExist(err) {
					return nil, err
				}
			}
		}
		result = append(result, Checkout{Path: path, Dirty: dirty, Porcelain: porcelain})
	}
	// Rebase and bisect can temporarily detach HEAD while reserving a branch.
	// Their worktree-local metadata still names the ref the user is operating on.
	common, err := run(gitBare(repo, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	if err != nil {
		return nil, err
	}
	dirs := []string{common}
	linked, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range linked {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(common, "worktrees", entry.Name()))
		}
	}
	for _, dir := range dirs {
		for _, marker := range []string{"rebase-merge/head-name", "rebase-apply/head-name", "BISECT_START", "rebase-merge/update-refs"} {
			data, err := os.ReadFile(filepath.Join(dir, marker))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			reserved := slices.Contains(strings.Split(strings.TrimSpace(string(data)), "\n"), "refs/heads/"+branch)
			if !reserved && !(marker == "BISECT_START" && strings.TrimSpace(string(data)) == branch) {
				continue
			}
			location := dir
			if dir != common {
				if file, err := os.ReadFile(filepath.Join(dir, "gitdir")); err == nil {
					location = filepath.Dir(strings.TrimSpace(string(file)))
				}
			}
			result = append(result, Checkout{Path: location, Dirty: true, Porcelain: "Git operation in progress (" + marker + ")"})
			break
		}
	}
	return result, nil
}

// BranchCheckoutPaths lists the worktrees holding a branch without scanning their files.
func BranchCheckoutPaths(repo, branch string) ([]string, error) {
	out, err := run(git(repo, "worktree", "list", "--porcelain", "-z"))
	if err != nil {
		return nil, err
	}
	var paths []string
	var path string
	for field := range strings.SplitSeq(out, "\x00") {
		if strings.HasPrefix(field, "worktree ") {
			path = strings.TrimPrefix(field, "worktree ")
		}
		if field == "branch refs/heads/"+branch {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func statusPorcelain(worktree string) (string, bool, error) {
	out, err := run(git(worktree, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=none"))
	if err != nil {
		return "", false, err
	}
	return out, out != "", nil
}

// Pruning examines the shared Git worktree registry. Keep it away from
// VibeQ worktrees that another goroutine is still adding or removing.
var worktreeRegistry sync.Mutex

// EnsureDetached creates or resets a vibeQ worktree at commit.
// Checkout and clean run only inside .vibeq/worktrees. Always detach first
// because a previous work command may have switched to a named branch.
func EnsureDetached(repo, worktree, commit string) error {
	if err := assertOurs(repo, worktree); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(worktree), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(worktree, ".git")); err == nil {
		if _, err := run(git(worktree, "checkout", "--detach", "--force", commit)); err != nil {
			return err
		}
		_, err = run(git(worktree, "clean", "-fd"))
		return err
	}
	worktreeRegistry.Lock()
	defer worktreeRegistry.Unlock()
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

func cherryPick(worktree, commit string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to cherry-pick in %s", worktree)
	}
	// Leave unresolved files for the caller. Disable reuse of previously
	// recorded resolutions: a different task needs its own decision.
	pick := func(option string) error {
		_, err := run(git(worktree, "-c", "rerere.enabled=false", "cherry-pick", "--no-edit", option, commit))
		return err
	}
	err := pick("--empty=drop")
	var usage *exec.ExitError
	if errors.As(err, &usage) && usage.ExitCode() == 129 {
		// Older Git versions support keeping, but not dropping, an
		// already-applied change. PrepareLanding compares the trees.
		err = pick("--keep-redundant-commits")
	}
	if err == nil {
		return nil
	}
	files, inspectErr := UnmergedFiles(worktree)
	if inspectErr != nil {
		return fmt.Errorf("could not inspect the merge result: %w", inspectErr)
	}
	if len(files) == 0 {
		return fmt.Errorf("could not apply the change in the private checkout: %w", err)
	}
	return &Conflict{Paths: files}
}

// CherryPickCandidate replays the full reviewed change when recreating a conflict for rework.
func CherryPickCandidate(worktree, base, candidate string) error {
	patch, err := landingPatch(worktree, base, candidate)
	if err != nil {
		return err
	}
	return cherryPick(worktree, patch)
}

func CherryPickAbort(worktree string) error {
	if !underWorktrees(worktree) {
		return fmt.Errorf("refusing to abort cherry-pick in %s", worktree)
	}
	_, err := run(git(worktree, "cherry-pick", "--abort"))
	return err
}

// landingPatch represents the entire reviewed tree as one change from its recorded base.
// A harness may have made several commits, including commits produced during rework.
func landingPatch(repo, base, candidate string) (string, error) {
	parents, err := run(git(repo, "show", "-s", "--format=%P", candidate))
	if err != nil {
		return "", err
	}
	if parents == base {
		return candidate, nil
	}
	message, err := run(git(repo, "show", "-s", "--format=%B", candidate))
	if err != nil {
		return "", err
	}
	cmd := git(repo, "commit-tree", candidate+"^{tree}", "-p", base, "-F", "-")
	cmd.Stdin = strings.NewReader(message + "\n")
	return run(cmd)
}

// PrepareLanding applies the entire base-to-candidate change to expected.
// The landing has one parent, even when the harness created several commits.
func PrepareLanding(repo, base, candidate, expected, mergeWorktree string) (string, error) {
	patch, err := landingPatch(repo, base, candidate)
	if err != nil {
		return "", err
	}
	if base == expected {
		return patch, nil
	}
	if err := EnsureDetached(repo, mergeWorktree, expected); err != nil {
		return "", err
	}
	if err := cherryPick(mergeWorktree, patch); err != nil {
		_ = CherryPickAbort(mergeWorktree)
		return "", err
	}
	head, err := Head(mergeWorktree)
	if err != nil || head == expected {
		return head, err
	}
	if same, err := SameTree(repo, head, expected); err != nil {
		return "", err
	} else if same {
		return expected, nil
	}
	return head, nil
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

// LandBranch sends exactly one update to the local repository. Git's receiver
// checks the expected ref and updates the index and files of an attached
// checkout together, including when that checkout is a linked worktree.
func LandBranch(repo, branch, next, old string) error {
	ref := "refs/heads/" + branch
	checkouts, err := BranchCheckouts(repo, branch)
	if err != nil {
		return err
	}
	policy := "refuse"
	if len(checkouts) > 0 {
		if len(checkouts) != 1 || checkouts[0].Dirty {
			return fmt.Errorf("target checkout became busy before delivery")
		}
		if err := protectLocalFiles(checkouts[0].Path, old, next); err != nil {
			return err
		}
		policy = "updateInstead"
	}
	// receive-pack has its own configuration; never persist this setting.
	receiver := "git -c receive.denyCurrentBranch=" + policy + " -c receive.denyNonFastForwards=true -c core.hooksPath=/dev/null receive-pack"
	_, err = run(git(repo, "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "push", "--no-verify", "--no-follow-tags", "--recurse-submodules=no", "--receive-pack="+receiver, "--force-with-lease="+ref+":"+old, "--", ".", next+":"+ref))
	if err != nil {
		if tip, e := RevParse(repo, ref); e == nil && tip != old {
			return ErrTipMoved
		}
	}
	return err
}

// updateInstead protects tracked modifications, but Git may overwrite an
// ignored file when a new tracked path arrives. Check incoming additions and
// their ancestors against untracked files, including ignored directories.
func protectLocalFiles(path, old, next string) error {
	changed, err := git(path, "diff", "--name-only", "--no-renames", "-z", old, next, "--").Output()
	if err != nil {
		return fmt.Errorf("inspect changed paths: %w", err)
	}
	names := make(map[string]bool)
	for name := range strings.SplitSeq(string(changed), "\x00") {
		names[name] = true
	}
	index, err := git(path, "ls-files", "-v", "-z").Output()
	if err != nil {
		return fmt.Errorf("inspect checkout index: %w", err)
	}
	for item := range strings.SplitSeq(string(index), "\x00") {
		if len(item) > 2 && names[item[2:]] && (item[0] == 'S' || (item[0] >= 'a' && item[0] <= 'z')) {
			return fmt.Errorf("checkout hides local changes to %s in %s; inspect its index flags before retrying", item[2:], path)
		}
	}
	added, err := git(path, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", old, next, "--").Output()
	if err != nil {
		return fmt.Errorf("inspect incoming files: %w", err)
	}
	if len(added) == 0 {
		return nil
	}
	local, err := git(path, "ls-files", "--others", "--directory", "-z").Output()
	if err != nil {
		return fmt.Errorf("inspect local files in %s: %w", path, err)
	}
	incomingNames := strings.Split(strings.TrimSuffix(string(added), "\x00"), "\x00")
	for entry := range strings.SplitSeq(string(local), "\x00") {
		name := strings.TrimSuffix(entry, "/")
		if name == "" {
			continue
		}
		for _, incoming := range incomingNames {
			if name == incoming || strings.HasPrefix(name, incoming+"/") || strings.HasPrefix(incoming, name+"/") {
				return fmt.Errorf("landing would overwrite a local path in %s: %s", path, name)
			}
		}
	}
	return nil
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
	worktreeRegistry.Lock()
	defer worktreeRegistry.Unlock()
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
	return gitContext(context.Background(), dir, args...)
}

func gitContext(ctx context.Context, dir string, args ...string) *exec.Cmd {
	hooks := hooksDir(dir)
	_ = os.MkdirAll(hooks, 0o755)
	all := append([]string{
		"-C", dir,
		"-c", "user.name=vibeQ",
		"-c", "user.email=vibeq@local",
		"-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=" + hooks,
	}, args...)
	cmd := exec.CommandContext(ctx, "git", all...)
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

// ChangedFiles describes the changes introduced by one candidate, independent
// of later activity on its target branch.
func ChangedFiles(repo, base, commit string) ([]string, error) {
	raw, err := git(repo, "diff", "--no-renames", "--name-status", "-z", base, commit, "--").Output()
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(raw), "\x00")
	var files []string
	for i := 0; i+1 < len(fields); i += 2 {
		verb := "Changed"
		switch fields[i] {
		case "A":
			verb = "Added"
		case "D":
			verb = "Deleted"
		case "M":
			verb = "Updated"
		}
		files = append(files, verb+" "+strings.Join(strings.Fields(fields[i+1]), " "))
	}
	return files, nil
}

// Check the rebuilt change for unresolved conflict markers, independently of
// project whitespace preferences or whether the assistant staged the files.
func CheckConflictResolution(repo, base, landing string) error {
	_, err := run(git(repo, "-c", "core.whitespace=-trailing-space,-space-before-tab,-indent-with-non-tab,-tab-in-indent", "diff", "--no-ext-diff", "--no-textconv", "--check", base, landing, "--"))
	return err
}

// ChangePreview reads a bounded, plain patch for the terminal. Disable
// external diff drivers and text conversions even when a project sets them.
func ChangePreview(repo, base, commit string) (string, error) {
	return previewFiles(repo, base, commit)
}

// FilePreview treats a path obtained from Git as a literal filename. Even
// filenames beginning with ':' or containing '*' can select just one file.
func FilePreview(repo, base, commit, file string) (string, error) {
	if file == "" || !objectID(base) || !objectID(commit) {
		return "", errors.New("choose a file and two revisions to compare")
	}
	return previewFiles(repo, base, commit, file)
}

func previewFiles(repo, base, commit string, paths ...string) (string, error) {
	const limit = 64 << 10
	args := []string{"--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", base, commit, "--"}
	cmd := git(repo, append(args, paths...)...)
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, limit+1))
	pipe.Close()
	waitErr := cmd.Wait()
	if readErr != nil {
		return "", readErr
	}
	if len(data) > limit {
		return string(data[:limit]) + "\n… Preview limited to 64 KiB.", nil
	}
	if waitErr != nil {
		return "", waitErr
	}
	return string(data), nil
}
