package engine

import (
	"context"
	"errors"
	"fmt"

	"vibeq/internal/github"
	"vibeq/internal/store"
)

// RefreshReviews reads only existing GitHub links. A link to a different
// service is local metadata and is never requested over the network.
func RefreshReviews(ctx context.Context, repo, parent, link string) (int, error) {
	st, err := store.Open(repo)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	var snap store.Snapshot
	if parent != "" {
		snap, err = st.TaskSnapshot(parent)
	} else {
		snap, err = st.Snapshot()
	}
	if err != nil {
		return 0, err
	}
	var results []error
	updated := 0
	client := github.Client{Dir: repo}
	type observation struct {
		review github.Review
		err    error
	}
	seen := make(map[github.Reference]observation)
	for _, t := range snap.Tasks {
		for _, pr := range t.Reviews {
			if link != "" && link != pr.URL {
				continue
			}
			ref, err := github.ParseLink(pr.URL)
			if err != nil {
				if link != "" {
					return updated, err
				}
				continue
			}
			o, ok := seen[ref]
			if !ok {
				o.review, o.err = client.Read(ctx, ref)
				seen[ref] = o
			}
			if err := ctx.Err(); err != nil {
				return updated, err
			}
			if err := st.SaveObservation(t.ID, pr, o.review, o.err); err != nil {
				results = append(results, err)
			} else if o.err != nil {
				results = append(results, fmt.Errorf("%s #%d: %w", ref.Project, ref.Number, o.err))
			} else {
				updated++
			}
		}
	}
	if len(seen) == 0 {
		return 0, errors.New("no matching GitHub pull requests. Open a task and press p to add a link")
	}
	return updated, errors.Join(results...)
}
