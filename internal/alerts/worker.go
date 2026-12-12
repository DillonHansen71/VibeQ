package alerts

import (
	"context"
	"maps"
	"slices"
	"time"

	"vibeq/internal/store"
	"vibeq/internal/userstate"
)

const (
	retryDelay  = time.Minute
	minInterval = 20 * time.Second
)

type watcher struct {
	repo    string
	st      *store.Store
	deliver func(context.Context, string) error
}

func (w *watcher) close() {
	if w.st != nil {
		w.st.Close()
		w.st = nil
	}
}

// Run follows an explicitly enabled choice in a long-running worker.
// Desktop failures never hold an engine slot or a database transaction.
func Run(ctx context.Context, repo string) {
	w := &watcher{repo: repo, deliver: send}
	defer w.close()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if err := w.poll(ctx, now.UTC()); err != nil {
				w.close()
			}
		}
	}
}

func (w *watcher) poll(ctx context.Context, now time.Time) error {
	dir, err := userstate.Dir(w.repo, "alerts")
	if err != nil {
		return err
	}
	prev, err := read(dir)
	if err != nil {
		return err
	}
	if prev.Mode == Off {
		w.close()
		return nil
	}
	if now.Before(prev.RetryAt) || now.Before(prev.LastSent.Add(minInterval)) {
		return nil
	}
	if w.st == nil {
		w.st, err = store.Open(w.repo)
		if err != nil {
			return err
		}
	}
	pos, err := w.st.ReadingPosition()
	if err != nil {
		return err
	}
	if prev.Cursor == pos.Latest {
		return nil
	}
	// If the project database was replaced, use the new stream from its
	// first event. The approval and settings still belong to this checkout.
	cursor := prev.Cursor
	if cursor > pos.Latest {
		cursor = 0
	}
	changes, err := w.st.RecapAfter(cursor)
	if err != nil {
		return err
	}
	if pos, err = w.st.ReadingPosition(); err != nil {
		return err
	}
	next, notice := prepare(prev, changes, pos.Seen)
	if notice != (summary{}) {
		current, err := read(dir)
		if err != nil {
			return err
		}
		if current.Version != prev.Version {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.deliver(ctx, notice.message()); err != nil {
			// Retain the previous cursor on failure. Read current decisions at
			// retry time, so a resolved question does not produce a stale alert.
			next = prev
			next.RetryAt = now.Add(retryDelay)
			next.Issue = err.Error()
		} else {
			next.LastSent = now
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A user can disable or change alerts while the desktop call is in
	// flight. Never replace that new choice with this worker's old copy.
	lock, err := userstate.Lock(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := read(dir)
	if err != nil {
		return err
	}
	if current.Version != prev.Version || current.Cursor != prev.Cursor {
		return nil
	}
	return userstate.Write(dir, fileName, next)
}

func prepare(prev Settings, changes store.Recap, seen int64) (Settings, summary) {
	result := prev
	result.Cursor = changes.Cursor
	result.Known = maps.Clone(prev.Known)
	if result.Known == nil {
		result.Known = map[string][]string{}
	}
	result.RetryAt, result.Issue = time.Time{}, ""
	var notice summary
	for _, row := range changes.Updates {
		delete(result.Known, row.ID)
		for _, d := range row.Decisions {
			fingerprint := remember(d)
			result.Known[row.ID] = append(result.Known[row.ID], fingerprint)
			if row.Last.Sequence > seen && !slices.Contains(prev.Known[row.ID], fingerprint) {
				notice.decisions++
			}
		}
		if row.Last.Sequence > seen && row.Finished && prev.Mode == All {
			notice.finished++
		}
	}
	return result, notice
}
