package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"vibeq/internal/engine"
	"vibeq/internal/store"
)

type batchInput struct {
	Key     string      `json:"request_id" jsonschema:"Stable key for the entire list. Keep the same input and key when retrying."`
	Items   []batchItem `json:"requests" jsonschema:"One to fifty separate requests, in the desired order."`
	Preview bool        `json:"preview_only,omitempty" jsonschema:"Set true to review assignments, duplicates and overlaps without queuing work."`
	Ordered bool        `json:"ordered,omitempty" jsonschema:"Wait for each preceding request to merge before starting the next."`
	Backlog bool        `json:"save_for_later,omitempty" jsonschema:"Save all cards until explicitly started."`
	After   []string    `json:"after,omitempty" jsonschema:"Existing task IDs from this connection that must merge before this batch."`
}

type batchItem struct {
	Description string   `json:"description" jsonschema:"One change described in plain language."`
	Success     string   `json:"success,omitempty" jsonschema:"An observable result, for example a saved choice surviving a reload."`
	Assignee    string   `json:"assignee,omitempty" jsonschema:"A profile from vibeq_project, auto for planner assignment, project for project routing, or omit to suggest a role."`
	After       []int    `json:"after_cards,omitempty" jsonschema:"Earlier positions in this batch to wait for. The first card is 1."`
	AfterTasks  []string `json:"after_tasks,omitempty" jsonschema:"Existing task IDs from this connection that must merge before just this card."`
}

type batchInputID struct {
	Batch string `json:"batch_id" jsonschema:"The ID returned by vibeq_submit_batch."`
}

type batchResult struct {
	Batch   string               `json:"batch_id,omitempty"`
	Tasks   []string             `json:"task_ids,omitempty"`
	Preview *engine.BatchPreview `json:"preview,omitempty"`
	Message string               `json:"message"`
}

func (c caller) submitBatch(ctx context.Context, in batchInput) (batchResult, error) {
	key := strings.TrimSpace(in.Key)
	if key == "" || len(key) > 256 || strings.IndexFunc(key, unsafeChar) != -1 || len(in.Items) == 0 || len(in.Items) > engine.MaxBatchSize || len(in.After) > 32 {
		return batchResult{}, errors.New("use a stable key, 1–50 requests and up to 32 prerequisites")
	}
	for _, id := range in.After {
		if err := c.owns(ctx, id); err != nil {
			return batchResult{}, err
		}
	}
	b := engine.Batch{Common: engine.Request{Branch: c.opts.Branch, Mode: c.opts.Mode, Delivery: c.opts.Delivery, Requester: c.opts.Name,
		BotScope: c.scope, BotProject: c.project, RequestID: key, Backlog: in.Backlog, After: in.After}, Ordered: in.Ordered}
	for i, item := range in.Items {
		if len(item.Assignee) > 120 || strings.IndexFunc(item.Assignee, unsafeChar) != -1 || len(item.After) > engine.MaxBatchSize || len(item.AfterTasks) > 32 {
			return batchResult{}, fmt.Errorf("check the role and prerequisites for card %d", i+1)
		}
		for _, id := range item.AfterTasks {
			if err := c.owns(ctx, id); err != nil {
				return batchResult{}, err
			}
		}
		b.Items = append(b.Items, engine.BatchItem{Description: item.Description, Success: item.Success, Assignee: item.Assignee, After: item.After, AfterTasks: item.AfterTasks})
	}
	if err := ctx.Err(); err != nil {
		return batchResult{}, err
	}
	if in.Preview {
		preview, err := engine.PreviewBatch(c.opts.Repo, b)
		if err != nil {
			return batchResult{}, batchError(err)
		}
		return batchResult{Preview: &preview, Message: "No tasks saved. Review any repeats and the order. The submitted list will include every card you supply."}, nil
	}
	result, err := engine.SubmitBatch(c.opts.Repo, b, "")
	if err != nil {
		return batchResult{}, batchError(err)
	}
	if err := c.ownsBatch(ctx, result); err != nil {
		return batchResult{}, err
	}
	return batchResult{Batch: result.ID, Tasks: result.Tasks, Message: "Saved in the supplied order. Use vibeq_task for the current status of each request."}, nil
}

func batchError(err error) error {
	switch {
	case strings.Contains(err.Error(), "request ID already used"):
		return errors.New("this request_id is in use with different input. Retry with the original list and options")
	case strings.Contains(err.Error(), "unknown work profile"):
		return errors.New("choose each assignee from vibeq_project")
	case strings.Contains(err.Error(), "can only wait for earlier cards"):
		return errors.New("after_cards can reference only earlier positions, starting with 1")
	default:
		return errors.New("check the request list, descriptions, roles, prerequisites and project settings")
	}
}

func (c caller) ownsBatch(ctx context.Context, b store.BatchReceipt) error {
	for _, id := range b.Tasks {
		if err := c.owns(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (c caller) startBatch(ctx context.Context, in batchInputID) (batchResult, error) {
	b, err := c.st.Batch(in.Batch)
	if err != nil || c.ownsBatch(ctx, b) != nil {
		return batchResult{}, errUnavailable
	}
	count, err := engine.StartBatch(c.opts.Repo, in.Batch)
	if err != nil {
		return batchResult{}, errProject
	}
	return batchResult{Batch: b.ID, Tasks: b.Tasks, Message: fmt.Sprintf("Started %d saved requests. Existing work is unchanged.", count)}, nil
}
