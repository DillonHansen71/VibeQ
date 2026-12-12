package engine

import (
	"context"
	"slices"
	"time"

	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// AddHistoryFiles attaches paths to the same version pairs that the
// terminal displays. One batch covers routed and childless requests.
func AddHistoryFiles(repo string, snap store.Snapshot, entries []store.HistoryEntry) {
	byTask := make(map[string][]gitx.RevisionRange, len(entries))
	merges := make(map[string][]store.MergeAttempt)
	for _, merge := range snap.Merges {
		if merge.Status == "delivered" {
			merges[merge.ParentID] = append(merges[merge.ParentID], merge)
		}
	}
	var all []gitx.RevisionRange
	for i := range snap.Tasks {
		t := &snap.Tasks[i]
		one := store.Snapshot{Merges: merges[t.ID]}
		for _, change := range one.Changes(*t) {
			pair := gitx.RevisionRange{Base: change.Base, Commit: change.Commit}
			byTask[t.ID] = append(byTask[t.ID], pair)
			all = append(all, pair)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := gitx.ChangedPaths(ctx, repo, all)
	for i := range entries {
		e := &entries[i]
		e.Files = nil
		e.FilesIncomplete = false
		for _, pair := range byTask[e.ID] {
			paths, ok := result[pair]
			e.FilesIncomplete = e.FilesIncomplete || !ok || paths.Incomplete
			e.Files = append(e.Files, paths.Files...)
		}
		slices.Sort(e.Files)
		e.Files = slices.Compact(e.Files)
	}
}
