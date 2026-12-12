package engine

import (
	"fmt"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// Manage uses the request the caller actually saw. Bringing a request
// back into the queue starts it from the branch as it stands today.
func Manage(st *store.Store, repo string, task store.Parent, change store.QueueChange) error {
	if change.Action == "resume" || change.Action == "start" {
		base, err := gitx.RevParse(repo, "refs/heads/"+task.TargetBranch)
		if err != nil {
			return fmt.Errorf("check the target branch %s before starting this request", task.TargetBranch)
		}
		change.Value = base
	}
	return st.Manage(task, change)
}
