package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// Summary types deliberately omit shell commands, prompts for other
// requests, raw check evidence, review comments, credentials and paths
// outside the project. A patch requires its own grant.
var (
	errUnavailable = errors.New("this request is unavailable to the connection")
	errProject     = errors.New("could not read the project. Check VibeQ on the project computer")
)

type empty struct{}
type projectInfo struct {
	Requester   string   `json:"requester"`
	Branch      string   `json:"branch"`
	Delivery    string   `json:"delivery"`
	Project     string   `json:"github_project,omitempty"`
	Mode        string   `json:"mode"`
	PerChat     bool     `json:"per_chat"`
	Permissions []string `json:"permissions"`
	Assignees   []string `json:"assignees"`
}

func (c caller) projectInfo(ctx context.Context, _ empty) (projectInfo, error) {
	o := c.opts
	info := projectInfo{Requester: o.Name, Branch: o.Branch, Delivery: o.Delivery, Project: c.project, Mode: o.Mode, PerChat: o.PerChat,
		Permissions: append([]string{"read"}, o.Allow...), Assignees: []string{"project", "auto"}}
	if config.NeedsSetup(o.Repo) {
		info.Assignees = []string{}
		return info, ctx.Err()
	}
	cfg, err := config.Load(o.Repo)
	if err != nil || cfg.ApplyTeam() != nil {
		return projectInfo{}, errProject
	}
	for _, profile := range append([]config.Profile{cfg.Profile}, cfg.Profiles...) {
		if profile.Name != "" && !slices.Contains(info.Assignees, profile.Name) {
			info.Assignees = append(info.Assignees, profile.Name)
		}
	}
	return info, ctx.Err()
}

func clip(s string, limit int) string {
	if len(s) > limit {
		end := limit
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end] + "…"
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return -1
		}
		return r
	}, s)
}

func (c caller) owns(ctx context.Context, id string) error {
	ok, err := c.st.OwnsTask(ctx, c.scope, id)
	if err != nil {
		return errProject
	}
	if !ok {
		return errUnavailable
	}
	return nil
}

func (c caller) snapshot(ctx context.Context, id string) (store.Snapshot, error) {
	if err := c.owns(ctx, id); err != nil {
		return store.Snapshot{}, err
	}
	s, err := c.st.TaskSnapshot(id)
	if err != nil || len(s.Tasks) != 1 {
		return store.Snapshot{}, errProject
	}
	t := &s.Tasks[0]
	if !c.matches(*t) {
		return store.Snapshot{}, errUnavailable
	}
	engine.RefreshFixTargets(c.opts.Repo, s)
	// A local person may later add a dependency outside the bot's scope.
	t.Related = slices.DeleteFunc(t.Related, func(link store.TaskLink) bool { return c.owns(ctx, link.ID) != nil })
	for i := range t.Related {
		t.Related[i].Title = clip(t.Related[i].Title, 240)
	}
	for i, p := range t.Prerequisites {
		if c.owns(ctx, p.ID) != nil {
			t.Prerequisites[i] = privatePrerequisite(p)
		} else {
			t.Prerequisites[i].Title = clip(p.Title, 240)
		}
	}
	return s, ctx.Err()
}

type card struct {
	BatchID    string `json:"batch_id,omitempty"`
	Position   int    `json:"batch_position,omitempty"`
	Decisions  int    `json:"decision_count"`
	Priority   string `json:"priority"`
	ID         string `json:"task_id"`
	Title      string `json:"title"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Progress   string `json:"progress"`
	Assignee   string `json:"assignee"`
	NeedsInput bool   `json:"needs_input"`
	Created    string `json:"created_at"`
}

func brief(s store.Snapshot) card {
	return summarizeCard(s.Tasks[0], len(s.Inbox()))
}

func summarizeCard(t store.Task, n int) card {
	title, _, _ := strings.Cut(t.Prompt, "\n")
	c := card{Priority: t.Priority, ID: t.ID, Title: clip(title, 300), Stage: t.Stage(), Status: t.Status, Progress: clip(t.Progress(), 400), Assignee: clip(t.Assignee(), 300), NeedsInput: n > 0, Decisions: n, Created: t.CreatedAt}
	if t.Batch != nil {
		c.BatchID = t.Batch.ID
		c.Position = t.Batch.Position
	}
	return c
}

type listInput struct {
	Batch  string `json:"batch_id,omitempty" jsonschema:"Limit results and counts to a batch submitted by this connection."`
	View   string `json:"view,omitempty" jsonschema:"Choose all, open, needs_input, done, saved, paused, or cancelled. Counts always cover all statuses."`
	Before string `json:"before,omitempty" jsonschema:"Continue with the next_before task ID from a previous page."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 25. Defaults to 10."`
}
type listResult struct {
	Counts     store.RequestCounts `json:"counts"`
	Tasks      []card              `json:"tasks"`
	NextBefore string              `json:"next_before,omitempty"`
}

func (c caller) list(ctx context.Context, in listInput) (listResult, error) {
	result := listResult{Tasks: []card{}}
	if in.Limit == 0 {
		in.Limit = 10
	}
	if in.Limit < 1 || in.Limit > 25 {
		return result, errors.New("choose a page size from 1 to 25")
	}
	switch in.View {
	case "", "all", "open", "needs_input", "done", "saved", "paused", "cancelled":
	default:
		return result, errors.New("choose all, open, needs_input, done, saved, paused or cancelled")
	}
	s, err := c.st.DelegatedCards(ctx, c.scope, in.Batch)
	if err != nil {
		return result, errProject
	}
	if in.Batch != "" && len(s.Tasks) == 0 {
		return result, errUnavailable
	}
	visible := make(map[string]bool, len(s.Tasks))
	for _, t := range s.Tasks {
		if !c.matches(t) {
			return listResult{}, errUnavailable
		}
		visible[t.ID] = true
	}
	if in.Before != "" && !visible[in.Before] {
		return result, errUnavailable
	}
	decisions := s.DecisionCounts()
	ready := in.Before == ""
	for _, t := range s.Tasks {
		n := decisions[t.ID]
		result.Counts.Count(t, n)
		if !ready {
			ready = t.ID == in.Before
			continue
		}
		if !listMatch(in.View, t, n) {
			continue
		}
		if len(result.Tasks) == in.Limit {
			result.NextBefore = result.Tasks[in.Limit-1].ID
			continue
		}
		for j, p := range t.Prerequisites {
			if !visible[p.ID] {
				t.Prerequisites[j] = privatePrerequisite(p)
			}
		}
		result.Tasks = append(result.Tasks, summarizeCard(t, n))
	}
	return result, ctx.Err()
}

func listMatch(view string, t store.Task, n int) bool {
	switch view {
	case "open":
		return t.Stage() != "Done" && t.Status != "cancelled"
	case "done":
		return t.Stage() == "Done"
	case "needs_input":
		return n > 0
	case "saved":
		return t.Status == "backlog"
	case "paused", "cancelled":
		return t.Status == view
	default:
		return true
	}
}

func (c caller) matches(t store.Task) bool {
	return t.Requester == c.opts.Name && t.TargetBranch == c.opts.Branch && t.Project == c.project && cmp.Or(t.Delivery, "local") == c.opts.Delivery
}

func privatePrerequisite(p store.Prerequisite) store.Prerequisite {
	state := "waiting"
	if p.Status == "complete" {
		state = "complete"
	}
	return store.Prerequisite{Title: "another project request", Status: state}
}

type taskInput struct {
	Task string `json:"task_id" jsonschema:"The ID returned by vibeq_submit or vibeq_list."`
}
type decision struct {
	ID          string   `json:"decision_id"`
	Part        string   `json:"part,omitempty"`
	Kind        string   `json:"kind"`
	Action      string   `json:"action,omitempty"`
	Message     string   `json:"message"`
	Proposal    string   `json:"proposal,omitempty"`
	Consequence string   `json:"consequence,omitempty"`
	Warning     string   `json:"warning,omitempty"`
	Revision    string   `json:"revision,omitempty"`
	Tools       []string `json:"available_tools"`
}
type pull struct {
	URL      string `json:"url"`
	State    string `json:"state"`
	Part     string `json:"part,omitempty"`
	Checks   string `json:"checks,omitempty"`
	Review   string `json:"review,omitempty"`
	Revision string `json:"revision,omitempty"`
}
type taskResult struct {
	Batch           *store.BatchPosition `json:"batch,omitempty"`
	Guidance        []store.Guidance     `json:"guidance,omitempty"`
	CheckNote       string               `json:"check_note,omitempty"`
	Related         []store.TaskLink     `json:"related,omitempty"`
	Request         card                 `json:"request"`
	Requester       string               `json:"requester"`
	Branch          string               `json:"branch"`
	Delivery        string               `json:"delivery"`
	Outcome         []string             `json:"outcome,omitempty"`
	Checks          []store.CheckResult  `json:"checks,omitempty"`
	Steps           []store.Assignment   `json:"steps,omitempty"`
	After           []store.Prerequisite `json:"prerequisites,omitempty"`
	Decisions       []decision           `json:"decisions"`
	Landing         string               `json:"landing_commit,omitempty"`
	PRs             []pull               `json:"pull_requests,omitempty"`
	Files           []string             `json:"files,omitempty"`
	FilesIncomplete bool                 `json:"files_incomplete,omitempty"`
}

func (c caller) task(ctx context.Context, in taskInput) (taskResult, error) {
	s, err := c.snapshot(ctx, in.Task)
	if err != nil {
		return taskResult{}, err
	}
	t := s.Tasks[0]
	r := taskResult{Batch: t.Batch, Request: brief(s), Requester: t.Requester, Branch: t.TargetBranch, Delivery: c.opts.Delivery,
		Outcome: t.Outcomes(), Guidance: t.Guidance(), Checks: t.Checks(), CheckNote: t.CheckLimit(), Steps: t.Assignments(), After: t.Prerequisites,
		Decisions: []decision{}, Landing: t.LandingCommit, Related: t.Related}
	if r.Batch != nil {
		r.Batch.Success = clip(r.Batch.Success, 1200)
	}
	for i, line := range r.Outcome {
		r.Outcome[i] = clip(line, 1200)
	}
	for i, part := range r.Steps {
		r.Steps[i].Deliverable = clip(part.Deliverable, 600)
	}
	for _, d := range s.Inbox() {
		item := decision{ID: d.ID, Part: d.SubtaskKey, Kind: d.Kind, Action: d.Action, Message: clip(d.Message, 3000), Proposal: clip(d.Proposal, 6000),
			Consequence: d.Consequence(), Revision: d.Candidate, Tools: c.actions(s, d)}
		if d.Conflict != nil {
			item.Warning = clip(d.Conflict.Warning, 500)
		}
		r.Decisions = append(r.Decisions, item)
	}
	for _, link := range t.Reviews {
		if link.ManagedID == "" {
			continue
		}
		pr := pull{URL: link.URL, State: link.State, Part: link.Part}
		if host := link.GitHub; host != nil {
			pr.State, pr.Checks, pr.Review, pr.Revision = host.State, host.Checks, host.Decision, host.HeadCommit
		}
		r.PRs = append(r.PRs, pr)
	}
	if c.enabled("diff") {
		for _, change := range s.Changes(t) {
			if len(r.Files) >= 20 {
				r.FilesIncomplete = true
				break
			}
			files, err := gitx.ChangedFiles(c.opts.Repo, change.Base, change.Commit)
			if err != nil {
				r.FilesIncomplete = true
				continue
			}
			for _, file := range files {
				if len(r.Files) >= 20 {
					r.FilesIncomplete = true
					break
				}
				r.Files = append(r.Files, clip(file, 300))
			}
		}
	}
	return r, ctx.Err()
}

type eventsInput struct {
	Task  string `json:"task_id,omitempty" jsonschema:"Limit to one request or omit for all your requests."`
	After int64  `json:"after,omitempty" jsonschema:"The cursor from your last page. Use 0 to replay available history."`
	Wait  int    `json:"wait_seconds,omitempty" jsonschema:"Wait up to 25 seconds for new activity."`
	Limit int    `json:"limit,omitempty" jsonschema:"Choose 1 to 100 events. Defaults to 50."`
}

func (c caller) events(ctx context.Context, in eventsInput) (store.EventPage, error) {
	if in.Limit == 0 {
		in.Limit = 50
	}
	if in.Wait < 0 || in.Wait > 25 || in.Limit < 1 || in.Limit > 100 || in.After < 0 {
		return store.EventPage{}, fmt.Errorf("choose 1–100 events, a nonnegative cursor and a wait of 0–25 seconds")
	}
	if in.Task != "" {
		if err := c.owns(ctx, in.Task); err != nil {
			return store.EventPage{}, err
		}
	}
	page, err := c.st.WaitEvents(ctx, store.EventQuery{Task: in.Task, BotScope: c.scope, After: in.After, Limit: in.Limit}, time.Duration(in.Wait)*time.Second)
	if err != nil {
		return store.EventPage{}, errProject
	}
	for i, e := range page.Events {
		if (e.Kind == "dependency" || e.Kind == "followup") && c.owns(ctx, e.Source) != nil {
			page.Events[i].Source = ""
		}
		if e.Kind == "review" {
			if link, err := c.st.Review(e.Task, e.Source); err != nil || link.ManagedID == "" {
				page.Events[i].Source, page.Events[i].Revision = "", ""
			}
		}
	}
	return page, nil
}
