package bot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

type submitInput struct {
	FollowUp    string   `json:"follow_up_to,omitempty" jsonschema:"Link to a previous request from this conversation. To wait for its merge, include its ID in after too."`
	RequestID   string   `json:"request_id" jsonschema:"Stable ID of the originating request. Reuse this exact key and input when retrying."`
	Description string   `json:"description" jsonschema:"State the change and how you will know it works. Use plain text."`
	Assignee    string   `json:"assignee,omitempty" jsonschema:"A profile from vibeq_project, auto to let VibeQ assign, or omit for normal project routing."`
	After       []string `json:"after,omitempty" jsonschema:"Task IDs from this connection whose changes must merge first."`
	Save        bool     `json:"save_for_later,omitempty" jsonschema:"Save in Backlog until explicitly started."`
}

type receipt struct {
	Task    string `json:"task_id"`
	Message string `json:"message"`
}

func (c caller) submit(ctx context.Context, in submitInput) (receipt, error) {
	key := strings.TrimSpace(in.RequestID)
	description := strings.TrimSpace(in.Description)
	if key == "" || len(key) > 256 || strings.IndexFunc(key, unsafeChar) != -1 {
		return receipt{}, errors.New("provide a stable request_id of 1–256 bytes")
	}
	if description == "" || len(description) > 16000 || strings.ContainsRune(description, 0) {
		return receipt{}, errors.New("describe the request and its success criteria in up to 16,000 bytes")
	}
	if len(in.After) > 32 {
		return receipt{}, errors.New("choose at most 32 prerequisites")
	}
	if in.FollowUp != "" {
		if err := c.owns(ctx, in.FollowUp); err != nil {
			return receipt{}, err
		}
	}
	for _, id := range in.After {
		if err := c.owns(ctx, id); err != nil {
			return receipt{}, err
		}
	}
	if in.Assignee == "project" {
		in.Assignee = ""
	}
	if len(in.Assignee) > 120 || strings.IndexFunc(in.Assignee, unsafeChar) != -1 {
		return receipt{}, errors.New("choose an assignee from vibeq_project")
	}
	if err := ctx.Err(); err != nil {
		return receipt{}, err
	}
	if c.project != "" {
		origin, err := gitx.GitHubOrigin(c.opts.Repo)
		if err != nil || !strings.EqualFold(origin.Project, c.project) {
			return receipt{}, errors.New("the GitHub project changed. Ask the owner to check the connection")
		}
	}
	id, err := engine.SubmitRequest(c.opts.Repo, engine.Request{Prompt: description, RequestID: key, Requester: c.opts.Name,
		Branch: c.opts.Branch, Delivery: c.opts.Delivery, Assign: in.Assignee, Mode: c.opts.Mode,
		After: in.After, Backlog: in.Save, BotScope: c.scope, BotProject: c.project, FollowUp: in.FollowUp})
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "request ID already used"):
			return receipt{}, errors.New("this request_id is already in use with different input. Use the original input to retry")
		case strings.Contains(err.Error(), "unknown work profile"):
			return receipt{}, errors.New("choose an assignee from vibeq_project")
		}
		return receipt{}, errors.New("could not save this request. Ask the owner to check the project and assistant settings")
	}
	if err := c.owns(ctx, id); err != nil {
		return receipt{}, err
	}
	return receipt{Task: id, Message: "Request saved. Use vibeq_task for its latest status."}, nil
}

func (c caller) start(ctx context.Context, in taskInput) (receipt, error) {
	s, err := c.snapshot(ctx, in.Task)
	if err != nil {
		return receipt{}, err
	}
	if s.Tasks[0].Status != "backlog" {
		return receipt{}, errors.New("only saved backlog requests can be started")
	}
	if err := engine.StartSaved(c.opts.Repo, in.Task); err != nil {
		return receipt{}, errors.New("could not start the saved request. Refresh its status")
	}
	return receipt{Task: in.Task, Message: "Queued. Work waits for prerequisites."}, nil
}

type decisionInput struct {
	Task     string `json:"task_id" jsonschema:"The task that owns the decision."`
	Decision string `json:"decision_id" jsonschema:"The exact current decision ID from vibeq_task."`
}

type replyInput struct {
	decisionInput
	Message string `json:"message" jsonschema:"A question or guidance, up to 4000 characters. This does not authorize a change."`
}

type revisionInput struct {
	decisionInput
	Revision string `json:"revision" jsonschema:"The full revision returned with the current decision."`
}

type changesInput struct {
	revisionInput
	Message string `json:"message" jsonschema:"Describe an edit to the displayed change and how to tell it works, up to 4000 characters."`
}

func (c caller) requestChanges(ctx context.Context, in changesInput) (receipt, error) {
	_, d, err := c.decision(ctx, in.decisionInput, "request_changes")
	if err != nil {
		return receipt{}, err
	}
	if d.Candidate == "" || d.Candidate != in.Revision {
		return receipt{}, errDecision
	}
	if err := c.st.RequestLocalRevision(d, in.Message); err != nil {
		return receipt{}, errors.New("could not request changes. Check your message and refresh the decision")
	}
	return receipt{Task: d.ParentID, Message: "Revision requested. Check the version on the next decision. The original stays available if the edit fails."}, nil
}

var errDecision = errors.New("this action is unavailable or the decision changed. Read vibeq_task again")

func matchingInput(s store.Snapshot, d store.Decision) (store.InputRequest, bool) {
	for _, in := range s.Inputs {
		if in.ID == d.RequestID && in.ParentID == d.ParentID && in.SubtaskID == d.SubtaskID && in.AwaitingReply() {
			return in, true
		}
	}
	return store.InputRequest{}, false
}

// The same allowlist drives tool discovery per decision and is enforced
// again on every call. A repair or retry of a paused merge can also
// resume delivery, so plan-only access cannot authorize it.
func (c caller) actions(s store.Snapshot, d store.Decision) []string {
	tools := []string{}
	add := func(grant, name string) {
		if c.enabled(grant) {
			tools = append(tools, "vibeq_"+name)
		}
	}
	switch d.Kind {
	case "merge":
		add("diff", "changes")
		add("revise", "request_changes")
		add("merge", "merge")
	case "publish":
		add("diff", "changes")
		add("publish", "publish")
	case "pull_request":
		// Host merges, third-party edits and comments are reviewed
		// directly in VibeQ by the project owner.
	default:
		in, ok := matchingInput(s, d)
		if !ok {
			return tools
		}
		add("reply", "reply")
		if d.Conflict != nil {
			add("reply", "propose_fix")
			if d.Conflict.Resolution != "" {
				add("diff", "changes")
				if d.Action == "apply_fix" {
					add("merge", "merge")
				}
			}
			return tools
		}
		if in.Phase == "merge" || in.BlockedTransition == "merge" || s.Tasks[0].Status == "merge_pending" {
			return tools
		}
		for _, sub := range s.Tasks[0].Subtasks {
			if sub.ID == d.SubtaskID && sub.Status == "merge_pending" {
				return tools
			}
		}
		if len(d.Proposal) > 6000 || d.Proposal == "" {
			return tools
		}
		switch d.Action {
		case "approve_plan", "revise_plan", "plan_repair", "apply_repair", "retry":
			add("approve", "approve")
		}
	}
	return tools
}

func (c caller) decision(ctx context.Context, in decisionInput, tool string) (store.Snapshot, store.Decision, error) {
	s, err := c.snapshot(ctx, in.Task)
	if err != nil {
		return store.Snapshot{}, store.Decision{}, err
	}
	for _, d := range s.Inbox() {
		if d.ID == in.Decision && slices.Contains(c.actions(s, d), "vibeq_"+tool) {
			return s, d, nil
		}
	}
	return s, store.Decision{}, errDecision
}

func (c caller) reply(ctx context.Context, in replyInput) (receipt, error) {
	return c.message(ctx, in, "reply")
}
func (c caller) propose(ctx context.Context, in replyInput) (receipt, error) {
	return c.message(ctx, in, "propose_fix")
}
func (c caller) message(ctx context.Context, in replyInput, tool string) (receipt, error) {
	text := strings.TrimSpace(in.Message)
	if text == "" || utf8.RuneCountInString(text) > 4000 || strings.ContainsRune(text, 0) {
		return receipt{}, errors.New("send a message of 1 to 4000 characters")
	}
	s, d, err := c.decision(ctx, in.decisionInput, tool)
	if err != nil {
		return receipt{}, err
	}
	q, ok := matchingInput(s, d)
	if !ok {
		return receipt{}, errDecision
	}
	if tool == "propose_fix" {
		err = c.st.RequestFix(q, text)
	} else {
		err = c.st.Reply(q, text)
	}
	if err != nil {
		return receipt{}, errDecision
	}
	return receipt{Task: d.ParentID, Message: "Guidance saved. Any approval must be given separately."}, nil
}

func (c caller) approve(ctx context.Context, in decisionInput) (receipt, error) {
	s, d, err := c.decision(ctx, in, "approve")
	if err != nil {
		return receipt{}, err
	}
	q, ok := matchingInput(s, d)
	if !ok || c.st.AcceptDecision(q) != nil {
		return receipt{}, errDecision
	}
	return receipt{Task: in.Task, Message: "The displayed step was approved. Delivery needs separate approval."}, nil
}

func (c caller) merge(ctx context.Context, in revisionInput) (receipt, error) {
	s, d, err := c.decision(ctx, in.decisionInput, "merge")
	if err != nil {
		return receipt{}, err
	}
	if in.Revision == "" || d.Candidate != in.Revision {
		return receipt{}, errDecision
	}
	switch d.Action {
	case "merge":
		err = c.st.ApproveMerge(d)
	case "apply_fix":
		q, ok := matchingInput(s, d)
		if !ok {
			return receipt{}, errDecision
		}
		err = c.st.AcceptDecision(q)
	default:
		return receipt{}, errDecision
	}
	if err != nil {
		return receipt{}, errDecision
	}
	return receipt{Task: in.Task, Message: "Local merge requested. Wait for confirmation before reporting completion."}, nil
}

func (c caller) publish(ctx context.Context, in revisionInput) (receipt, error) {
	_, d, err := c.decision(ctx, in.decisionInput, "publish")
	if err != nil {
		return receipt{}, err
	}
	if in.Revision == "" || d.Candidate != in.Revision || c.st.RespondPublication(d) != nil {
		return receipt{}, errDecision
	}
	return receipt{Task: in.Task, Message: "Publication requested. Wait for the pull request URL. Merging on GitHub is a separate decision."}, nil
}

type patchResult struct {
	Revision  string `json:"revision"`
	Patch     string `json:"patch"`
	Truncated bool   `json:"truncated"`
}

func (c caller) changes(ctx context.Context, in revisionInput) (patchResult, error) {
	s, d, err := c.decision(ctx, in.decisionInput, "changes")
	if err != nil {
		return patchResult{}, err
	}
	if in.Revision == "" || d.Candidate != in.Revision {
		return patchResult{}, errDecision
	}
	var base string
	if d.Conflict != nil {
		base = d.Conflict.Target
	} else {
		for _, edit := range s.Changes(s.Tasks[0]) {
			if edit.ChildID == d.SubtaskID && edit.Commit == in.Revision {
				base = edit.Base
				break
			}
		}
	}
	if base == "" {
		return patchResult{}, errDecision
	}
	diff, err := gitx.ChangePreview(c.opts.Repo, base, in.Revision)
	if err != nil {
		return patchResult{}, errProject
	}
	const limit = 32000
	return patchResult{Revision: in.Revision, Patch: clip(diff, limit), Truncated: len(diff) > limit}, ctx.Err()
}
