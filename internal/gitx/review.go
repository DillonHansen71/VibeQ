package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"vibeq/internal/github"
)

var reviewID = regexp.MustCompile(`^[a-f0-9]{12}$`)
var commitOID = regexp.MustCompile(`^[a-f0-9]{40}$`)

type Origin struct {
	Project     string
	fetch, push string
}

// GitHubOrigin resolves both sides of the named remote. Refuse split push
// destinations and aliases that could send an approved diff elsewhere.
func GitHubOrigin(repo string) (Origin, error) {
	fetch, err := run(gitBare(repo, "remote", "get-url", "--all", "origin"))
	if err != nil {
		return Origin{}, errors.New("this project needs a GitHub origin to open pull requests")
	}
	project, err := github.Project(fetch)
	if err != nil {
		return Origin{}, err
	}
	push, err := run(gitBare(repo, "remote", "get-url", "--push", "--all", "origin"))
	target, parseErr := github.Project(push)
	if err != nil || parseErr != nil || !strings.EqualFold(project, target) {
		return Origin{}, errors.New("the project's fetch and push destinations must be the same GitHub repository")
	}
	return Origin{Project: project, fetch: fetch, push: push}, nil
}

// Never echo Git's remote diagnostics. A credential helper or server may
// have written private data there. Bound the lifetime of the entire process
// group, including credential prompts and ssh children.
func reviewRemote(ctx context.Context, repo string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	cmd := gitContext(ctx, repo, args...)
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "SSH_ASKPASS_REQUIRE=never")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("could not %s the GitHub branch. Check the connection and repository access", args[0])
	}
	return strings.TrimSpace(string(out)), nil
}

func reviewOrigin(repo, project string) (Origin, error) {
	origin, err := GitHubOrigin(repo)
	if err != nil {
		return Origin{}, err
	}
	if !strings.EqualFold(origin.Project, project) {
		return Origin{}, fmt.Errorf("the GitHub origin changed. Expected %s", project)
	}
	return origin, nil
}

// FetchReviewBase updates only a VibeQ-owned ref. It never checks out the
// target, moves a local branch or replaces the user's FETCH_HEAD.
func FetchReviewBase(ctx context.Context, repo, project, branch, work string) (string, error) {
	origin, err := reviewOrigin(repo, project)
	if err != nil {
		return "", err
	}
	if !reviewID.MatchString(work) || branch == "" {
		return "", errors.New("invalid review target")
	}
	if _, err = run(gitBare(repo, "check-ref-format", "refs/heads/"+branch)); err != nil {
		return "", errors.New("invalid target branch")
	}
	dest := "refs/vibeq/review-base/" + work
	if _, err = reviewRemote(ctx, repo, "fetch", "--no-write-fetch-head", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--", origin.fetch, "+refs/heads/"+branch+":"+dest); err != nil {
		return "", err
	}
	return RevParse(repo, dest)
}

// ReviewTitle describes only content that is already present in the diff.
// Private prompts, conversations, check commands and agent logs stay local.
func ReviewTitle(repo, base, candidate string) (string, error) {
	files, err := ChangedFiles(repo, base, candidate)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", errors.New("the proposed pull request has no changes")
	}
	_, name, _ := strings.Cut(files[0], " ")
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.In(r, unicode.Bidi_Control):
			return -1
		case r == '@', r == '#':
			return '_'
		}
		return r
	}, name)
	if v := []rune(name); len(v) > 90 {
		name = string(v[:89]) + "…"
	}
	if name == "" {
		name = "project files"
	}
	title := "Update " + name
	if len(files) > 1 {
		title += fmt.Sprintf(" and %d more", len(files)-1)
	}
	return title, nil
}

// PublicCandidate creates the exact commit the user will see and approve.
// Only the resulting tree is included, not the private intermediate commits
// and messages produced by a harness. Repeating this after a crash is stable.
func PublicCandidate(repo, base, candidate, previous, title string) (string, error) {
	if !commitOID.MatchString(base) || !commitOID.MatchString(candidate) || previous != "" && !commitOID.MatchString(previous) {
		return "", errors.New("invalid review revision")
	}
	parents := []string{"-p", base}
	if previous != "" {
		parents = []string{"-p", previous}
		contains, err := IsAncestor(repo, base, previous)
		if err != nil {
			return "", err
		}
		if !contains {
			parents = append(parents, "-p", base)
		}
	}
	date, err := run(git(repo, "show", "-s", "--format=%cI", candidate))
	if err != nil {
		return "", err
	}
	args := append([]string{"commit-tree", candidate + "^{tree}"}, parents...)
	cmd := git(repo, append(args, "-F", "-")...)
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	cmd.Stdin = strings.NewReader(title + "\n")
	return run(cmd)
}

// PublishReview sends one reviewed ref. The empty lease creates a new
// branch only if absent. Later revisions must extend exactly the last
// acknowledged head, and a lost push response is safe to retry.
func PublishReview(ctx context.Context, repo, project, work, base, candidate, previous string) error {
	if !reviewID.MatchString(work) || !commitOID.MatchString(base) || !commitOID.MatchString(candidate) || previous != "" && !commitOID.MatchString(previous) {
		return errors.New("invalid publication details")
	}
	origin, err := reviewOrigin(repo, project)
	if err != nil {
		return err
	}
	ref := "refs/heads/vibeq/" + work
	raw, err := reviewRemote(ctx, repo, "ls-remote", "--heads", "--", origin.push, ref)
	if err != nil {
		return err
	}
	head, remoteRef, _ := strings.Cut(raw, "\t")
	if raw != "" && remoteRef != ref {
		return errors.New("could not confirm the GitHub branch")
	}
	if head == candidate {
		return nil
	}
	if head != previous {
		return errors.New("the GitHub branch changed. No one else's work was overwritten")
	}
	parents, err := run(git(repo, "show", "-s", "--format=%P", candidate))
	if err != nil {
		return err
	}
	if (previous == "" && parents != base) || (previous != "" && parents != previous && parents != previous+" "+base) {
		return errors.New("the proposed change includes unexpected history. Review it again")
	}
	_, err = reviewRemote(ctx, repo, "push", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+previous, "--", origin.push, candidate+":"+ref)
	return err
}

// PrepareRevision recreates the published change on the current target.
// Keep genuine conflicts visible to the assigned assistant. An unrelated
// Git failure must never be treated as a conflict to work around.
func PrepareRevision(repo, wt, base, previous, tip string) (bool, error) {
	if tip == base {
		return false, EnsureDetached(repo, wt, previous)
	}
	if err := EnsureDetached(repo, wt, tip); err != nil {
		return false, err
	}
	if err := CherryPickCandidate(wt, base, previous); err != nil {
		if !errors.Is(err, ErrConflict) {
			return false, errors.New("could not replay the published change on the latest target. Check it on GitHub")
		}
		return true, nil
	}
	return false, nil
}

func SameTree(repo, a, b string) (bool, error) {
	x, err := RevParse(repo, a+"^{tree}")
	if err != nil {
		return false, err
	}
	y, err := RevParse(repo, b+"^{tree}")
	return x == y, err
}

// FetchReviewHead reads GitHub's pull request ref into an isolated ref.
// It neither checks out the code nor runs the project's checks.
func FetchReviewHead(ctx context.Context, repo string, ref github.Reference, work, expected string) error {
	if ref.Number < 1 || !reviewID.MatchString(work) || !commitOID.MatchString(expected) {
		return errors.New("invalid review revision")
	}
	origin, err := reviewOrigin(repo, ref.Project)
	if err != nil {
		return err
	}
	dest := "refs/vibeq/review-head/" + work
	source := fmt.Sprintf("refs/pull/%d/head", ref.Number)
	if _, err = reviewRemote(ctx, repo, "fetch", "--no-write-fetch-head", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--", origin.fetch, "+"+source+":"+dest); err != nil {
		return err
	}
	if got, err := RevParse(repo, dest+"^{commit}"); err != nil || got != expected {
		return errors.New("the pull request changed. Refresh it before checking this revision")
	}
	return nil
}

// Keep each offered revision reachable independently of user branches
// and detached assistant worktrees, even after a draft is set aside.
func PinReview(repo, work, commit string) error {
	if !reviewID.MatchString(work) || !localObject.MatchString(commit) {
		return errors.New("invalid review revision")
	}
	_, err := run(git(repo, "update-ref", "refs/vibeq/versions/"+work+"/"+commit, commit))
	return err
}

// PreviewHostedMerge calculates the combined tree in the object database.
// Never move a branch, create a merge in the current checkout or resolve
// conflicts when the user's intent is only to merge reviewed code.
func PreviewHostedMerge(ctx context.Context, repo, target, head string) (string, error) {
	if !commitOID.MatchString(target) || !commitOID.MatchString(head) {
		return "", errors.New("invalid merge revisions")
	}
	out, err := gitContext(ctx, repo, "merge-tree", "--write-tree", target, head).Output()
	tree := strings.TrimSpace(string(out))
	if err != nil || !commitOID.MatchString(tree) {
		return "", errors.New("could not combine the changes locally. Check the pull request for conflicts and try again")
	}
	if same, err := SameTree(repo, target, tree); err != nil || same {
		return "", errors.New("this pull request would make no file changes. Check whether it was already merged")
	}
	return run(gitContext(ctx, repo, "commit-tree", tree, "-p", target, "-p", head, "-m", "Preview GitHub merge"))
}
