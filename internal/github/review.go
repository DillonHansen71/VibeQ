package github

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed pull.graphql
var pullQuery string

// Review is the last observation from GitHub. It must remain distinct from
// both the local delivery state and a person's manually reported status.
type Review struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	State       string    `json:"state"`
	Draft       bool      `json:"draft,omitempty"`
	Fork        bool      `json:"fork,omitempty"`
	Base        string    `json:"base"`
	Head        string    `json:"head"`
	BaseCommit  string    `json:"base_commit"`
	HeadCommit  string    `json:"head_commit"`
	MergeCommit string    `json:"merge_commit,omitempty"`
	Decision    string    `json:"decision,omitempty"`
	Mergeable   string    `json:"mergeable"`
	MergeState  string    `json:"merge_state,omitempty"`
	Checks      string    `json:"checks"`
	CheckCount  int       `json:"check_count,omitempty"`
	Failing     []string  `json:"failing,omitempty"`
	Feedback    []Comment `json:"feedback,omitempty"`
	UpdatedAt   string    `json:"updated_at"`
}

type Comment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	File   string `json:"file,omitempty"`
	At     string `json:"at"`
	URL    string `json:"url,omitempty"`
}

func (r Review) Status() string {
	switch {
	case r.State == "merged" || r.State == "closed":
		return r.State
	case r.Decision == "changes_requested":
		return "changes requested"
	case r.Draft:
		return "draft"
	case r.Decision == "approved":
		return "approved"
	case r.Decision == "review_required":
		return "review required"
	default:
		return "open"
	}
}

func (r Review) Summary() string {
	s := fmt.Sprintf("GitHub #%d · %s", r.Number, r.Status())
	if r.State == "open" && r.Mergeable == "conflicting" {
		s += " · conflict"
	}
	if r.Checks != "none" && r.Checks != "" {
		s += " · checks " + r.Checks
	}
	return s
}

type apiComment struct {
	Author                      struct{ Login string }
	Body, State, CreatedAt, URL string
}

type apiPull struct {
	Number                                                              int
	Title, URL, State, HeadRefName, HeadRefOID, BaseRefName, BaseRefOID string
	ReviewDecision, Mergeable, MergeStateStatus, UpdatedAt              string
	IsDraft, IsCrossRepository                                          bool
	MergeCommit                                                         struct{ OID string }
	Commits                                                             struct {
		Nodes []struct {
			Commit struct {
				OID               string
				StatusCheckRollup *struct {
					State    string
					Contexts struct {
						TotalCount int
						Nodes      []struct{ Name, Status, Conclusion, Context, State string }
					}
				}
			}
		}
	}
	LatestReviews, Comments struct{ Nodes []apiComment }
	ReviewThreads           struct {
		Nodes []struct {
			IsResolved, IsOutdated bool
			Path                   string
			Comments               struct{ Nodes []apiComment }
		}
	}
}

func (c Client) Read(ctx context.Context, ref Reference) (Review, error) {
	if !ValidProject(ref.Project) || ref.Number < 1 {
		return Review{}, errors.New("invalid GitHub review")
	}
	owner, name, _ := strings.Cut(ref.Project, "/")
	input := map[string]any{"query": pullQuery, "variables": map[string]any{"owner": owner, "name": name, "number": ref.Number}}
	var response struct {
		Data struct {
			Repository struct{ PullRequest *apiPull }
		}
		Errors []any
	}
	if err := c.api(ctx, "graphql", input, &response); err != nil {
		return Review{}, err
	}
	p := response.Data.Repository.PullRequest
	if p == nil || len(response.Errors) > 0 {
		return Review{}, errors.New("could not read the full pull request. Check your GitHub access")
	}
	return p.review(ref)
}

func (p apiPull) review(ref Reference) (Review, error) {
	if !strings.EqualFold(ref.URL(), p.URL) || p.Number != ref.Number || !objectID.MatchString(p.HeadRefOID) ||
		p.BaseRefOID != "" && !objectID.MatchString(p.BaseRefOID) ||
		p.MergeCommit.OID != "" && !objectID.MatchString(p.MergeCommit.OID) ||
		p.BaseRefName == "" || p.HeadRefName == "" || !slices.Contains([]string{"OPEN", "CLOSED", "MERGED"}, p.State) {
		return Review{}, errors.New("GitHub returned inconsistent review details. Check the link and try again")
	}
	r := Review{
		Number: p.Number, Title: clean(p.Title, 240), State: strings.ToLower(p.State),
		Draft: p.IsDraft, Fork: p.IsCrossRepository, Base: p.BaseRefName, Head: p.HeadRefName,
		BaseCommit: p.BaseRefOID, HeadCommit: p.HeadRefOID, MergeCommit: p.MergeCommit.OID,
		Decision: strings.ToLower(p.ReviewDecision), Mergeable: strings.ToLower(p.Mergeable), MergeState: strings.ToLower(p.MergeStateStatus),
		UpdatedAt: p.UpdatedAt, Checks: "none",
	}
	if len(p.Commits.Nodes) > 0 {
		head := p.Commits.Nodes[0].Commit
		if head.OID != p.HeadRefOID {
			return Review{}, errors.New("the pull request changed during refresh. Try again")
		}
		if roll := head.StatusCheckRollup; roll != nil {
			r.CheckCount = roll.Contexts.TotalCount
			switch roll.State {
			case "SUCCESS":
				r.Checks = "passed"
			case "ERROR", "FAILURE":
				r.Checks = "failed"
			default:
				r.Checks = "pending"
			}
			for _, item := range roll.Contexts.Nodes {
				if item.State == "FAILURE" || item.State == "ERROR" {
					r.Failing = append(r.Failing, clean(item.Context, 120))
				} else if item.Status == "COMPLETED" && !slices.Contains([]string{"SUCCESS", "SKIPPED", "NEUTRAL", ""}, item.Conclusion) {
					r.Failing = append(r.Failing, clean(item.Name, 120))
				}
			}
		}
	}
	add := func(c apiComment, file string) {
		body := clean(c.Body, 1200)
		if body == "" || c.State == "DISMISSED" {
			return
		}
		link := ""
		if strings.HasPrefix(c.URL, ref.URL()+"#") || strings.HasPrefix(c.URL, ref.URL()+"/") {
			link = clean(c.URL, 512)
		}
		r.Feedback = append(r.Feedback, Comment{Author: clean(c.Author.Login, 100), Body: body, File: clean(file, 240), At: c.CreatedAt, URL: link})
	}
	for _, c := range p.Comments.Nodes {
		add(c, "")
	}
	for _, c := range p.LatestReviews.Nodes {
		add(c, "")
	}
	for _, thread := range p.ReviewThreads.Nodes {
		if !thread.IsOutdated && !thread.IsResolved {
			for _, c := range thread.Comments.Nodes {
				add(c, thread.Path)
			}
		}
	}
	slices.SortStableFunc(r.Feedback, func(a, b Comment) int { return strings.Compare(b.At, a.At) })
	r.Feedback = r.Feedback[:min(12, len(r.Feedback))]
	return r, nil
}

// Strip terminal controls and bound externally supplied text before saving it.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > limit {
		return string([]rune(s)[:limit-1]) + "…"
	}
	return s
}

// MergeBarrier is shared by the UI, the request gate and the worker's live
// recheck. Unknown or missing checks are distinct from a clean report with
// no configured checks. Branch protection remains authoritative at GitHub.
func (r Review) MergeBarrier() string {
	switch {
	case r.State != "open" || r.Fork:
		return "Only open reviews from this project can be merged here."
	case r.Draft:
		return "Mark the draft ready for review on GitHub."
	case !objectID.MatchString(r.BaseCommit) || !objectID.MatchString(r.HeadCommit):
		return "Refresh the branch details before merging."
	case r.Decision == "changes_requested":
		return "Reviewers asked for changes."
	case r.Decision != "" && r.Decision != "approved":
		return "Waiting for a GitHub review."
	case r.Mergeable == "conflicting" || r.MergeState == "dirty":
		return "Resolve the conflicts before merging."
	case r.Checks == "failed":
		return "Fix the failing GitHub checks first."
	case r.Checks != "passed" && r.Checks != "none":
		return "Waiting for GitHub checks."
	case r.MergeState == "behind":
		return "Update this pull request with the latest target changes."
	case r.MergeState == "blocked":
		return "GitHub has blocked merging. Check the project's requirements."
	case r.Mergeable != "mergeable" || r.MergeState != "clean" && r.MergeState != "has_hooks":
		return "Refresh when GitHub has confirmed this can be merged."
	}
	return ""
}
