package engine

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

// Only the dispatcher chooses work. A parent has at most one active job,
// including its repairs and child landings. The merge slot spans preparation,
// checks, the ref update, publication, and cleanup for every target branch.
func runQueue(ctx context.Context, st *store.Store, repo string, forever bool, stopWhenIdle func() bool) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	type result struct {
		parent string
		err    error
	}
	finished := make(chan result)
	active := map[string]bool{}
	merging := ""
	start := func(parent string, run func() error) {
		active[parent] = true
		workers.Go(func() {
			r := result{parent, run()}
			select {
			case finished <- r:
			case <-ctx.Done():
			}
		})
	}
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	limit := config.DefaultQueue().ParallelTasks
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if settings, err := config.ReadQueue(repo); err == nil {
			limit = settings.ParallelTasks
		}
		scheduled, err := dispatchDue(st, repo)
		if err != nil {
			return err
		}
		if merging == "" {
			if err := resumeCheckoutMerges(st, repo); err != nil {
				return err
			}
			parent, child, err := st.NextLanding(slices.Collect(maps.Keys(active)))
			if err != nil {
				return err
			}
			if parent != "" {
				merging = parent
				start(parent, func() error { return landTask(ctx, st, repo, parent, child) })
			}
		}
		working := len(active)
		if merging != "" {
			working--
		}
		for working < limit {
			busy := slices.Collect(maps.Keys(active))
			in, ok, err := st.NextRepair(busy)
			if err != nil {
				return err
			}
			if ok {
				start(in.ParentID, func() error { return processRepair(ctx, st, repo, in) })
			} else {
				question, found, err := st.NextDiscussion(busy)
				if err != nil {
					return err
				}
				if found {
					start(question.ParentID, func() error { return discussInput(ctx, st, repo, question) })
					working++
					continue
				}
				task, ok, err := st.NextActionable(busy)
				if err != nil {
					return err
				}
				if !ok {
					break
				}
				start(task.ID, func() error { return workTask(ctx, st, repo, task) })
			}
			working++
		}
		if scheduled {
			continue
		}
		if len(active) == 0 && (!forever || (stopWhenIdle != nil && stopWhenIdle())) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C: // New submissions and settings can arrive during a long job.
		case r := <-finished:
			delete(active, r.parent)
			if merging == r.parent {
				merging = ""
			}
			if r.err != nil && !errors.Is(r.err, errBlocked) && !errors.Is(r.err, errIdle) && !errors.Is(r.err, errQueueBusy) {
				return r.err
			}
		}
	}
}

func workTask(ctx context.Context, st *store.Store, repo string, task store.Parent) error {
	err := advancePipeline(ctx, st, repo, task)
	if err == nil || ctx.Err() != nil || errors.Is(err, errIdle) || errors.Is(err, errBlocked) || errors.Is(err, ErrFaultInjected) {
		return err
	}
	log.Printf("task %s: %v", task.ID, err)
	return block(st, task.ID, "work", "work", err.Error(), "")
}

func landTask(ctx context.Context, st *store.Store, repo, parentID, childID string) error {
	task, err := st.GetParent(parentID)
	if err != nil {
		return err
	}
	var sub store.Subtask
	if childID == "" {
		err = advanceMerge(ctx, st, repo, task)
	} else {
		sub, err = st.GetSubtask(childID)
		if err != nil {
			return err
		}
		err = advanceSubtaskMerge(ctx, st, repo, task, sub)
	}
	if err == nil || ctx.Err() != nil || errors.Is(err, errBlocked) || errors.Is(err, errQueueBusy) || errors.Is(err, ErrFaultInjected) {
		return err
	}
	log.Printf("merge %s: %v", parentID, err)
	if childID != "" {
		return blockSub(st, sub, "merge", "merge", err.Error(), "")
	}
	return block(st, parentID, "merge", "merge", err.Error(), "")
}
