package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Client uses the existing GitHub CLI login. Credentials never enter the
// project settings, task snapshots, command line or displayed errors.
type Client struct {
	Dir string
}

func (c Client) api(ctx context.Context, path string, payload, out any) error {
	return c.request(ctx, "POST", path, payload, out)
}

func (c Client) request(ctx context.Context, method, path string, payload, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"api", "--hostname", "github.com", path}
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
		args = append(args, "--method", method, "--input", "-")
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), "GH_HOST=github.com", "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_PAGER=cat", "NO_COLOR=1", "GH_DEBUG=")
	cmd.Stdin = bytes.NewReader(body)
	stdout := limitedBuffer{remaining: 8 << 20}
	stderr := limitedBuffer{remaining: 4096}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return fmt.Errorf("GitHub request interrupted: %w", ctx.Err())
		case errors.Is(err, exec.ErrNotFound):
			return fmt.Errorf("install GitHub CLI and sign in to use GitHub reviews")
		case strings.Contains(stderr.data.String(), "401") || strings.Contains(stderr.data.String(), "gh auth login"):
			return fmt.Errorf("sign in with GitHub CLI to use GitHub reviews")
		case strings.Contains(stderr.data.String(), "rate limit") || strings.Contains(stderr.data.String(), "429"):
			return fmt.Errorf("GitHub is limiting requests. Try again later")
		case strings.Contains(stderr.data.String(), "404"):
			return fmt.Errorf("GitHub could not find the project or pull request. Check the link and your access")
		case strings.Contains(stderr.data.String(), "403"):
			return fmt.Errorf("GitHub denied this request. Check your access and try again")
		case method == "PUT" && strings.Contains(stderr.data.String(), "409"):
			return fmt.Errorf("the pull request changed. Review the latest version before merging")
		case method == "PUT" && (strings.Contains(stderr.data.String(), "405") || strings.Contains(stderr.data.String(), "422")):
			return fmt.Errorf("GitHub declined this merge. Check required reviews, checks and the project's allowed merge methods")
		case strings.Contains(stderr.data.String(), "422"):
			return fmt.Errorf("GitHub could not open this pull request. Check the branches and retry")
		default:
			return fmt.Errorf("GitHub request failed. Check your connection and GitHub CLI access")
		}
	}
	if stdout.overflow || json.Unmarshal(stdout.data.Bytes(), out) != nil {
		return fmt.Errorf("GitHub returned an incomplete or unreadable response")
	}
	return nil
}

func ValidMergeMethod(method string) bool {
	return method == "merge" || method == "squash" || method == "rebase"
}

// Merge asks GitHub to merge only the selected PR at the approved head.
// Never bypass protection rules or automatically switch merge methods.
func (c Client) Merge(ctx context.Context, ref Reference, head, method string) error {
	if !ValidProject(ref.Project) || ref.Number <= 0 || !objectID.MatchString(head) || !ValidMergeMethod(method) {
		return fmt.Errorf("invalid GitHub merge details")
	}
	var result struct {
		Merged bool
		SHA    string
	}
	path := fmt.Sprintf("repos/%s/pulls/%d/merge", ref.Project, ref.Number)
	if err := c.request(ctx, "PUT", path, map[string]string{"sha": head, "merge_method": method}, &result); err != nil {
		return err
	}
	if !result.Merged || !objectID.MatchString(result.SHA) {
		return fmt.Errorf("GitHub did not confirm the merge. Refresh the pull request")
	}
	return nil
}

type limitedBuffer struct {
	data      bytes.Buffer
	remaining int
	overflow  bool
}

// Implement io.Writer without embedding a promoted ReadFrom that bypasses
// the bound when os/exec copies from a pipe.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.remaining)
	b.remaining -= n
	b.overflow = b.overflow || n < len(p)
	_, _ = b.data.Write(p[:n])
	return len(p), nil
}

type branchPR struct {
	Number int
	Head   struct {
		Ref, SHA string
		Repo     struct {
			FullName string `json:"full_name"`
		}
	}
	Base struct{ Ref string }
}

// FindOrCreate is safe to repeat after an interruption, including a lost
// creation response. Check closed and merged reviews too. Never create a
// replacement silently, or attach an unrelated branch with the same name.
func (c Client) FindOrCreate(ctx context.Context, project, base, head, commit, title, description string, ensureBranch func() error) (Reference, error) {
	if !ValidProject(project) || !strings.HasPrefix(head, "vibeq/") || base == "" || base == head || !objectID.MatchString(commit) {
		return Reference{}, fmt.Errorf("invalid GitHub publication details")
	}
	owner, _, _ := strings.Cut(project, "/")
	endpoint := "repos/" + project + "/pulls"
	query := url.Values{"state": {"all"}, "head": {owner + ":" + head}, "per_page": {"2"}}
	var found []branchPR
	if err := c.api(ctx, endpoint+"?"+query.Encode(), nil, &found); err != nil {
		return Reference{}, err
	}
	if found == nil {
		return Reference{}, errors.New("could not confirm whether the GitHub branch already has a review")
	}
	var pr branchPR
	switch len(found) {
	case 0:
		// Only publish after looking up existing reviews. A completed PR
		// can have its branch deleted before we recover a lost response.
		if err := ensureBranch(); err != nil {
			return Reference{}, err
		}
		body := map[string]any{"title": title, "body": description, "head": head, "base": base, "maintainer_can_modify": false}
		if err := c.api(ctx, endpoint, body, &pr); err != nil {
			return Reference{}, err
		}
	case 1:
		pr = found[0]
	default:
		return Reference{}, fmt.Errorf("several GitHub reviews match this branch. Check them on GitHub")
	}
	if pr.Number <= 0 || pr.Head.Ref != head || pr.Base.Ref != base || !strings.EqualFold(pr.Head.Repo.FullName, project) || pr.Head.SHA != commit {
		return Reference{}, fmt.Errorf("the GitHub review does not match the approved branch and revision")
	}
	return Reference{project, pr.Number}, nil
}

// CheckDestination runs before a write, so an unavailable GitHub CLI or a
// project renamed or transferred after submission cannot cause a blind push.
func (c Client) CheckDestination(ctx context.Context, project string) error {
	if !ValidProject(project) {
		return fmt.Errorf("invalid GitHub project")
	}
	var response struct {
		FullName           string `json:"full_name"`
		Archived, Disabled bool
		Permissions        *struct{ Push bool }
	}
	if err := c.api(ctx, "repos/"+project, nil, &response); err != nil {
		return err
	}
	if !strings.EqualFold(response.FullName, project) || response.Archived || response.Disabled {
		return fmt.Errorf("this repository moved or is no longer available for changes")
	}
	if response.Permissions != nil && !response.Permissions.Push {
		return fmt.Errorf("the signed-in GitHub account cannot push to this project")
	}
	return nil
}
