package bot

import (
	"context"
	"errors"
	"strings"

	"vibeq/internal/store"
)

type historyInput struct {
	Task      string `json:"task_id,omitempty" jsonschema:"Search only this connection's specified task."`
	Text      string `json:"text,omitempty" jsonschema:"Phrase from a proposal or message. Omit it to see recent discussions."`
	Reference int64  `json:"reference,omitempty" jsonschema:"A timeline number from an earlier result, to reopen that discussion."`
	Before    int64  `json:"before,omitempty" jsonschema:"Use the next_before value from a previous page for older discussions."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Page size from 1 to 10. Defaults to 3."`
}

type historyResult struct {
	Discussions []discussion `json:"discussions"`
	NextBefore  int64        `json:"next_before,omitempty"`
}

type discussion struct {
	Reference int64        `json:"reference"`
	Task      string       `json:"task_id"`
	Title     string       `json:"title"`
	Phase     string       `json:"phase"`
	Status    string       `json:"status"`
	Updated   string       `json:"updated_at"`
	Messages  []store.Turn `json:"messages"`
	Truncated bool         `json:"truncated"`
}

func (c caller) history(ctx context.Context, in historyInput) (historyResult, error) {
	if in.Limit == 0 {
		in.Limit = 3
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Before < 0 || in.Reference < 0 || in.Reference > 0 && in.Before > 0 || len(in.Text) > 240 || in.Limit < 1 || in.Limit > 10 || strings.IndexFunc(in.Text, unsafeChar) != -1 {
		return historyResult{}, errors.New("use a phrase up to 240 bytes, one reference or page cursor, and a limit of 1–10")
	}
	if in.Task != "" {
		if err := c.owns(ctx, in.Task); err != nil {
			return historyResult{}, err
		}
	}
	threads, err := c.st.Transcripts(ctx, store.TranscriptQuery{Scope: c.scope, Task: in.Task, Text: in.Text, Reference: in.Reference, Before: in.Before, Limit: in.Limit + 1})
	if err != nil {
		return historyResult{}, errProject
	}
	page := historyResult{Discussions: []discussion{}}
	if len(threads) > in.Limit {
		threads = threads[:in.Limit]
		page.NextBefore = threads[len(threads)-1].Reference
	}
	for _, r := range threads {
		d := discussion{Task: r.Task, Title: clip(r.Title, 240), Reference: r.Reference, Phase: clip(r.Phase, 80), Status: r.Status, Updated: r.UpdatedAt}
		low, high := max(0, len(r.Turns)-6), len(r.Turns)
		if in.Text != "" && low > 0 {
			needle := strings.ToLower(in.Text)
			for i := len(r.Turns) - 1; i >= 0; i-- {
				turn := r.Turns[i]
				if strings.Contains(strings.ToLower(turn.Message), needle) || strings.Contains(strings.ToLower(turn.Proposal), needle) {
					low = max(0, min(i-2, len(r.Turns)-6))
					high = min(len(r.Turns), low+6)
					break
				}
			}
		}
		d.Truncated = low > 0 || high < len(r.Turns)
		for _, turn := range r.Turns[low:high] {
			if len(turn.Message) > 720 || len(turn.Proposal) > 720 {
				d.Truncated = true
			}
			turn.Actor = clip(turn.Actor, 100)
			turn.Message = clip(turn.Message, 720)
			turn.Proposal = clip(turn.Proposal, 720)
			turn.Action = clip(turn.Action, 80)
			d.Messages = append(d.Messages, turn)
		}
		page.Discussions = append(page.Discussions, d)
	}
	return page, nil
}
