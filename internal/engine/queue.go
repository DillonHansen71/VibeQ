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
	pool := newPool(st)
	ctx = context.WithValue(ctx, assistantPoolKey{}, pool)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	type result struct {
		parent string
		err    error
	}
	finished := make(chan result)
	active := map[string]bool{}
	merging := ""
	hosted := ""
	refreshing := ""
	// A single pass must finish even if polling a large project takes
	// longer than the refresh interval. New publications are always due.
	refreshThrough := store.Now()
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
			pool.update(settings.AssistantLimits)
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
		if hosted == "" {
			pub, ok, err := st.NextPublication(slices.Collect(maps.Keys(active)))
			if err != nil {
				return err
			}
			if ok {
				hosted = pub.ParentID
				start(hosted, func() error { return processPublication(ctx, st, repo, pub) })
			}
		}
		if refreshing == "" {
			if forever {
				refreshThrough = store.Now()
			}
			pub, ok, err := st.NextRefresh(slices.Collect(maps.Keys(active)), refreshThrough)
			if err != nil {
				return err
			}
			if ok {
				refreshing = pub.ParentID
				start(refreshing, func() error { return processPublication(ctx, st, repo, pub) })
			}
		}
		working := len(active)
		if merging != "" {
			working--
		}
		if hosted != "" {
			working--
		}
		if refreshing != "" {
			working--
		}
		for working < limit {
			busy := slices.Collect(maps.Keys(active))
			fix, ok, err := st.NextFix(busy)
			if err != nil {
				return err
			}
			if ok {
				start(fix.ParentID, func() error { return proposeFix(ctx, st, repo, fix) })
				working++
				continue
			}
			revision, ok, err := st.NextRevision(busy)
			if err != nil {
				return err
			}
			if ok {
				start(revision.ParentID, func() error { return revisePR(ctx, st, repo, revision) })
				working++
				continue
			}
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
			if hosted == r.parent {
				hosted = ""
			}
			if refreshing == r.parent {
				refreshing = ""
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
