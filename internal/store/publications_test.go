package store

import (
	"errors"
	"strings"
	"testing"

	"vibeq/internal/github"
)

func TestHostedReviewsIsolateActions(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const project = "org/app"
	const parent = "parent"
	const work = "feature"
	const candidate = "1111111111111111111111111111111111111111"
	const other = "2222222222222222222222222222222222222222"
	must(st.InsertParent(Parent{ID: parent, Delivery: DeliverGitHub, Project: project, TargetBranch: "main", Status: "running"}))
	must(st.SaveRouting(parent, "", "", []Subtask{{ID: work, Key: "a", Required: true}, {ID: "dependent", Key: "b", DependsOn: []string{"a"}, Required: true}, {ID: "doc", Key: "c", Required: true}}))
	must(st.SetSubtaskStatus(work, "running"))
	must(st.SetSubtaskCandidate(work, candidate))
	p := Publication{ParentID: parent, WorkID: work, BaseCommit: other, Candidate: candidate, Title: "Email"}
	must(st.ReadyToPublish(p))
	load := func() Publication { t.Helper(); pub, err := st.Publication(work); must(err); return pub }
	next := func(want string) {
		t.Helper()
		pub, ok, err := st.NextPublication(nil)
		must(err)
		if !ok {
			pub, ok, err = st.NextRefresh(nil, Now())
			must(err)
		}
		if ok != (want != "") || pub.State != want {
			t.Fatalf("want %q, got %+v %v", want, pub, ok)
		}
	}
	next("")
	if err := st.RequestMerge(work); err == nil {
		t.Fatal("local merge should be unavailable")
	}
	first := load()
	must(st.QueuePublication(first))
	if err := st.QueuePublication(first); !errors.Is(err, ErrPublicationChanged) {
		t.Fatal(err)
	}
	next("queued")
	if _, ok, err := st.NextPublication([]string{parent}); err != nil || ok {
		t.Fatal("busy", err, ok)
	}
	must(st.PublicationFailed(load(), errors.New("offline")))
	next("")
	if err := st.QueuePublication(first); !errors.Is(err, ErrPublicationChanged) {
		t.Fatal("stale approval", err)
	}
	must(st.QueuePublication(load()))
	ref := github.Reference{Project: project, Number: 33}
	must(st.Published(load(), ref))
	next("watching")
	pr := func() ReviewLink { t.Helper(); r, err := st.Review(parent, ref.URL()); must(err); return r }
	if err := st.EditReview(parent, pr(), "remove"); err == nil {
		t.Fatal("silently removed managed link")
	}
	if err := st.LinkReview(parent, ref.URL(), "merged"); err == nil {
		t.Fatal("accepted a manual merge report")
	}
	review := github.Review{Number: 33, State: "merged", Base: "main", Head: p.Branch(), HeadCommit: other, MergeCommit: strings.Repeat("a", 40)}
	must(st.SaveObservation(parent, pr(), review, nil))
	if got := load(); got.State != "changed" {
		t.Fatal(got)
	}
	next("")
	review.HeadCommit = candidate
	review.State = "closed"
	must(st.SaveObservation(parent, pr(), review, nil))
	if got := load(); got.State != "closed" {
		t.Fatal(got)
	}
	review.State = "open"
	must(st.SaveObservation(parent, pr(), review, nil))
	next("")
	sub, ok, err := st.NextRunnableSubtask(parent)
	if err != nil || !ok || sub.ID != "doc" {
		t.Fatalf("independent work must run first %+v %v", sub, err)
	}
	must(st.SetSubtaskStatus("doc", "review"))
	review.State = "merged"
	must(st.SaveObservation(parent, pr(), review, nil))
	next("verifying")
	if _, ok, err := st.NextRunnableSubtask(parent); err != nil || ok {
		t.Fatal("premature dependency release")
	}
	must(st.ConfirmHostedMerge(load()))
	next("")
	sub, ok, err = st.NextRunnableSubtask(parent)
	if err != nil || !ok || sub.ID != "dependent" {
		t.Fatalf("dependent work not released %+v %v", sub, err)
	}
	if after, err := st.GetParent(parent); err != nil || after.Status != "running" || after.LandingCommit != "" {
		t.Fatal(after, err)
	}
}

func TestOpenAndMergedFinishLines(t *testing.T) {
	for _, finish := range []string{DeliverReview, DeliverGitHub} {
		t.Run(finish, func(t *testing.T) {
			st, err := Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ref := github.Reference{Project: "org/app", Number: 1}
			head := strings.Repeat("c", 40)
			must(st.InsertParent(Parent{ID: "p", Status: "running", TargetBranch: "main", Project: ref.Project, Delivery: finish, CandidateCommit: head}))
			must(st.ReadyToPublish(Publication{ParentID: "p", WorkID: "p", Title: "Theme", BaseCommit: strings.Repeat("d", 40), Candidate: head}))
			pub := func() Publication { p, err := st.Publication("p"); must(err); return p }
			status := func(want string) {
				t.Helper()
				snap, err := st.TaskSnapshot("p")
				must(err)
				task := snap.Tasks[0]
				if task.Status != want || task.LandingCommit != "" || len(task.Publications) != 1 {
					t.Fatal(want, task)
				}
			}
			must(st.QueuePublication(pub()))
			must(st.Published(pub(), ref))
			status("review")
			info := github.Review{Number: 1, Head: pub().Branch(), Base: "main", HeadCommit: head, State: "open"}
			sync := func() { pr, err := st.Review("p", ref.URL()); must(err); must(st.SaveObservation("p", pr, info, nil)) }
			sync()
			if finish == DeliverReview {
				status("published")
			} else {
				status("review")
			}
			info.State = "closed"
			sync()
			status("review")
			info.State = "merged"
			info.MergeCommit = strings.Repeat("1", 40)
			sync()
			must(st.ConfirmHostedMerge(pub()))
			status("complete")
		})
	}
}
