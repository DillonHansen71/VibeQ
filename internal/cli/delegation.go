package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// These commands use the same decisions, conversations and approvals as the
// terminal. A bot can send a reply without scraping logs or simulating keys.
func delegation(repo, command string, args []string) error {
	// Even a read command can be the first action in a new project.
	// Prepare the local exclude before SQLite creates any files.
	if err := config.EnsureStorage(repo); err != nil {
		return err
	}
	if command == "pr" && len(args) > 0 && args[0] == "sync" {
		if len(args) > 3 {
			return fmt.Errorf("usage: vibeq pr sync [task [url]]")
		}
		var task, url string
		if len(args) > 1 {
			task = args[1]
		}
		if len(args) > 2 {
			url = args[2]
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		n, err := engine.RefreshReviews(ctx, repo, task, url)
		if n > 0 {
			fmt.Println("GitHub links refreshed:", n)
		}
		return err
	}
	if command == "manage" {
		const usage = "usage: vibeq manage <task> pause|resume|cancel|restore|priority <level>|assign <role>"
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("%s", usage)
		}
		change := store.QueueChange{Action: args[1]}
		if change.Action == "start" {
			return fmt.Errorf("%s", usage)
		}
		if (change.Action == "priority" || change.Action == "assign") != (len(args) == 3) {
			return fmt.Errorf("%s", usage)
		}
		if len(args) == 3 {
			change.Value = args[2]
		}
		st, err := store.Open(repo)
		if err != nil {
			return err
		}
		defer st.Close()
		task, err := st.GetParent(args[0])
		if err != nil {
			return fmt.Errorf("choose an existing task")
		}
		if err := engine.Manage(st, repo, task, change); err != nil {
			return err
		}
		fmt.Println("Updated", task.ID)
		return nil
	}
	if command == "start" {
		if len(args) != 1 {
			return fmt.Errorf("usage: vibeq start <task>")
		}
		if err := engine.StartSaved(repo, args[0]); err != nil {
			return err
		}
		fmt.Println("Queued", args[0])
		return nil
	}
	st, err := store.Open(repo)
	if err != nil {
		return err
	}
	defer st.Close()
	if command == "pr" {
		if len(args) > 0 && args[0] == "keep" {
			if len(args) != 4 {
				return fmt.Errorf("usage: vibeq pr keep <task> <url> <draft revision>")
			}
			link, err := st.Review(args[1], args[2])
			if err != nil || link.ManagedID == "" {
				return store.ErrReviewChanged
			}
			p, err := st.Publication(link.ManagedID)
			if err != nil || p.ParentID != args[1] || p.URL != args[2] || p.Candidate != args[3] {
				return store.ErrPublicationChanged
			}
			if err := st.SetAsideRevision(p); err != nil {
				return err
			}
			fmt.Println("Revision set aside. Tracking the GitHub pull request again.")
			return nil
		}
		if len(args) > 0 && args[0] == "merge" {
			if len(args) != 5 && len(args) != 6 {
				return fmt.Errorf("usage: vibeq pr merge <task> <url> <target revision> <head revision> [merge|squash|rebase]")
			}
			method := "merge"
			if len(args) == 6 {
				method = args[5]
			}
			link, err := st.Review(args[1], args[2])
			if err != nil {
				return fmt.Errorf("open the task and choose an existing pull request")
			}
			if err := st.RequestHostedMerge(args[1], link, args[3], args[4], method); err != nil {
				return err
			}
			fmt.Println("Queued GitHub merge after checking the combined result.")
			return nil
		}
		if len(args) > 0 && (args[0] == "diff" || args[0] == "recheck") {
			if args[0] == "diff" && len(args) != 3 {
				return fmt.Errorf("usage: vibeq pr diff <task> <url>")
			}
			if args[0] == "recheck" && len(args) != 4 {
				return fmt.Errorf("usage: vibeq pr recheck <task> <url> <full revision>")
			}
			link, err := st.Review(args[1], args[2])
			if err != nil {
				return fmt.Errorf("open the task and choose an existing pull request")
			}
			if args[0] == "recheck" {
				if err := st.RequestRecheck(args[1], link, args[3]); err != nil {
					return err
				}
				fmt.Println("Queued the selected GitHub edits for the task's review and check settings.")
				return nil
			}
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			defer cancel()
			change, err := engine.ReviewDelta(ctx, repo, args[1], link)
			if err != nil {
				return err
			}
			patch, err := gitx.ChangePreview(repo, change.Base, change.Commit)
			if err != nil {
				return err
			}
			fmt.Println(change.Label, change.Base, "→", change.Commit)
			fmt.Println(safePatch(patch))
			return nil
		}
		if len(args) > 0 && args[0] == "revise" {
			if len(args) < 4 {
				return fmt.Errorf("usage: vibeq pr revise <task> <url> <requested changes>")
			}
			link, err := st.Review(args[1], args[2])
			if err != nil {
				return fmt.Errorf("open the task and choose an existing pull request")
			}
			if err := st.RequestRevision(args[1], link, strings.Join(args[3:], " ")); err != nil {
				return err
			}
			fmt.Println("Revision requested. Review the result in Needs me before publishing.")
			return nil
		}
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("usage: vibeq pr <task> <url> [open|changes|approved|merged|closed]")
		}
		state := ""
		if len(args) == 3 {
			state = args[2]
		}
		if err := st.LinkReview(args[0], args[1], state); err != nil {
			return err
		}
		fmt.Println("Local review link saved for", args[0])
		return nil
	}
	if command == "after" {
		if len(args) < 2 {
			return fmt.Errorf("usage: vibeq after <task> <prerequisites... | --clear>")
		}
		p, err := st.GetParent(args[0])
		if err != nil {
			return fmt.Errorf("could not load request %q: %w", args[0], err)
		}
		ids := args[1:]
		if len(ids) == 1 && ids[0] == "--clear" {
			ids = nil
		}
		if err := st.SetPrerequisites(p, ids); err != nil {
			return err
		}
		fmt.Println("Updated prerequisites for", p.ID)
		return nil
	}
	if command == "diff" {
		if len(args) != 1 {
			return fmt.Errorf("usage: vibeq diff <conflict decision>")
		}
		snap, err := st.Snapshot()
		if err != nil {
			return err
		}
		for _, d := range snap.Inbox() {
			if d.ID != args[0] || d.Conflict == nil {
				continue
			}
			for _, change := range d.Conflict.Changes(d.SubtaskID) {
				patch, err := gitx.ChangePreview(repo, change.Base, change.Commit)
				if err != nil {
					return err
				}
				fmt.Println(change.Label, change.Base, "→", change.Commit)
				fmt.Println(safePatch(patch))
			}
			return nil
		}
		return store.ErrDiscussionChanged
	}
	if command == "reply" || command == "accept" || command == "publish" || command == "verify" || command == "propose" || command == "request-changes" {
		return respond(st, repo, command, args)
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "output JSON")
	if command == "recap" {
		return readRecap(st, fs, asJSON, args)
	}
	var wait time.Duration
	var query store.EventQuery
	var filter store.HistoryFilter
	var batch string
	if command == "inbox" || command == "queue" {
		fs.Func("batch", "limit results to this batch", func(id string) error {
			if strings.TrimSpace(id) == "" {
				return errUnknownBatch
			}
			batch = id
			return nil
		})
	} else if command == "show" {
		fs.DurationVar(&wait, "wait", 0, "wait for a decision or completion")
	} else if command == "events" {
		fs.DurationVar(&wait, "wait", 0, "wait for activity")
		fs.Int64Var(&query.After, "after", 0, "resume after a previous cursor")
		fs.IntVar(&query.Limit, "limit", 100, "page size")
		fs.StringVar(&query.Requester, "from", "", "requester name")
	} else if command == "history" {
		fs.StringVar(&filter.Requester, "from", "", "requester name")
		fs.StringVar(&filter.Assignee, "by", "", "assigned assistant")
		fs.StringVar(&filter.Branch, "branch", "", "branch name")
		fs.StringVar(&filter.File, "file", "", "changed path")
		fs.StringVar(&filter.Since, "since", "", "updated on or after this UTC date")
		fs.StringVar(&filter.Before, "before", "", "updated before this UTC date")
		fs.Func("area", "search category", func(area string) error {
			for _, name := range store.SearchAreas {
				if strings.EqualFold(area, string(name)) {
					filter.Area = name
					return nil
				}
			}
			return fmt.Errorf("choose all, files, decisions, people, checks, branches, dates or pull requests")
		})
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if command == "overlaps" {
		if fs.NArg() > 1 {
			return fmt.Errorf("usage: vibeq overlaps [--json] [task]")
		}
		return printOverlaps(st, repo, fs.Arg(0), *asJSON)
	}
	if command == "assistants" {
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: vibeq assistants [--json]")
		}
		return assistants(st, repo, *asJSON)
	}
	if command == "discussion" {
		ref, err := strconv.ParseInt(strings.TrimPrefix(fs.Arg(0), "#"), 10, 64)
		if err != nil || ref <= 0 || fs.NArg() != 1 {
			return fmt.Errorf("usage: vibeq discussion [--json] <timeline number>")
		}
		records, err := st.Transcripts(context.Background(), store.TranscriptQuery{Reference: ref, Limit: 1})
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return fmt.Errorf("no recorded conversation for this event")
		}
		r := records[0]
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(r)
		}
		fmt.Printf("Discussion #%d · %s · %s · %s\n", ref, r.Task, safePatch(r.Title), r.Status)
		for _, msg := range r.Turns {
			sender := "Assistant"
			if msg.Role == "user" {
				sender = "Local user"
				if msg.Actor != "" {
					sender = "Bot · " + safePatch(msg.Actor)
				}
			}
			fmt.Println(sender, "·", safePatch(msg.Message))
			if msg.Proposal != "" {
				fmt.Println(" ", safePatch(msg.Proposal))
			}
		}
		return nil
	}
	if command == "events" {
		if fs.NArg() > 1 || query.Limit < 1 || query.Limit > 500 || query.After < 0 || wait < 0 {
			return fmt.Errorf("usage: vibeq events [--json] [--from name] [--after cursor] [--limit 1–500] [--wait 30s] [task]")
		}
		query.Task = fs.Arg(0)
		if query.Task != "" {
			if _, err := st.GetParent(query.Task); err != nil {
				return err
			}
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		page, err := st.WaitEvents(ctx, query, wait)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(page)
		}
		for _, e := range page.Events {
			item := e.Task
			if e.Subtask != "" {
				item += "/" + e.Subtask
			}
			fmt.Printf("%d · %s · %s · %s\n", e.Sequence, e.At, item, e.Label())
		}
		if page.HasMore {
			fmt.Printf("More activity available. Continue with --after %d\n", page.Cursor)
		}
		if len(page.Events) == 0 {
			fmt.Println("No new activity")
		}
		return nil
	}
	if command == "history" {
		filter.Text = strings.Join(fs.Args(), " ")
		if err := filter.Validate(); err != nil {
			return err
		}
		snap, err := st.Snapshot()
		if err != nil {
			return err
		}
		history, err := st.History(snap)
		if err != nil {
			return err
		}
		engine.AddHistoryFiles(repo, snap, history)
		matches := make([]store.HistoryEntry, 0)
		partial := false
		for _, h := range history {
			partial = partial || h.FilesIncomplete
			line, ok := filter.Match(h)
			if !ok {
				continue
			}
			matches = append(matches, h)
			if !*asJSON {
				fmt.Printf("%s · %s · %s · %s\n", h.ID, safePatch(h.Branch), safePatch(h.Title), safePatch(h.Progress))
				if line != "" {
					fmt.Println(" ", safePatch(strings.Join(strings.Fields(line), " ")))
				}
			}
		}
		if partial {
			fmt.Fprintln(os.Stderr, "Some file changes are unavailable. Search results by file may be incomplete.")
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(matches)
		}
		if len(matches) == 0 {
			fmt.Println("No matching tasks")
		}
		return nil
	}
	if command == "batches" {
		if fs.NArg() > 1 || fs.NArg() == 1 && fs.Arg(0) == "" {
			return errors.New("usage: vibeq batches [--json] [batch-id]")
		}
		return printBatches(st, fs.Arg(0), *asJSON)
	}
	if command == "inbox" || command == "queue" {
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: vibeq %s [--json] [--batch id]", command)
		}
		snap, err := st.Snapshot()
		if err != nil {
			return err
		}
		engine.RefreshFixTargets(repo, snap)
		var keep map[string]bool
		if batch != "" {
			keep = snap.BatchTaskIDs(batch)
			if len(keep) == 0 {
				return errUnknownBatch
			}
		}
		if command == "queue" {
			rows := snap.DeliveryQueue()
			if keep != nil {
				rows = slices.DeleteFunc(rows, func(row store.DeliveryItem) bool { return !keep[row.ParentID] })
			}
			if *asJSON {
				return json.NewEncoder(os.Stdout).Encode(rows)
			}
			if len(rows) == 0 {
				fmt.Println("No merges or pull requests waiting")
			}
			for _, row := range rows {
				label := row.Title
				if row.SubtaskKey != "" {
					label += " · " + row.SubtaskKey
				}
				if row.Requester != "" {
					label += " · From " + row.Requester
				}
				fmt.Printf("%s · %s · %s · %s\n  %s\n", safePatch(row.Label()), safePatch(row.Branch), row.WorkID(), safePatch(label), safePatch(row.Detail()))
				if row.DecisionID != "" {
					fmt.Println("  Decision ·", row.DecisionID)
				}
			}
			return nil
		}
		decisions := snap.Inbox()
		if keep != nil {
			decisions = slices.DeleteFunc(decisions, func(d store.Decision) bool { return !keep[d.ParentID] })
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(decisions)
		}
		if len(decisions) == 0 {
			fmt.Println("All caught up")
		}
		for _, d := range decisions {
			printDecision(d)
		}
		return nil
	}
	if fs.NArg() != 1 || wait < 0 {
		return fmt.Errorf("usage: vibeq show [--json] [--wait 30s] <task>")
	}
	return show(st, repo, fs.Arg(0), *asJSON, wait)
}

func printDecision(d store.Decision) {
	title := d.Title
	if d.SubtaskKey != "" {
		title += " · " + d.SubtaskKey
	}
	if d.Requester != "" {
		title += " · From " + d.Requester
	}
	fmt.Printf("%s  %s · %s · %s\n  %s\n", d.ID, d.Kind, safePatch(d.Branch), safePatch(title), safePatch(d.Message))
	if d.Proposal != "" {
		fmt.Println("  Proposed ·", safePatch(d.Proposal))
	}
	if text := d.Consequence(); text != "" {
		fmt.Println(" ", text)
	}
	if text := d.Impact(); text != "" {
		fmt.Println(" ", text)
	}
	if d.Conflict != nil {
		if d.Conflict.Warning != "" {
			fmt.Println(" ", d.Conflict.Warning)
		}
		fmt.Println("  Compare the changes · vibeq diff", d.ID)
		if d.Conflict.Resolution == "" || d.Action == "propose_fix" {
			fmt.Println("  Request a private fix · vibeq propose", d.ID)
		}
	}
	if d.Action == "publish" {
		fmt.Println("  Publish this revision · vibeq publish", d.ID)
	}
	if d.Kind == "merge" {
		fmt.Println("  Request edits · vibeq request-changes", d.ID, "<changes>")
	}
	if d.Action == "verify" {
		fmt.Println("  Check this merge again · vibeq verify", d.ID)
	}
	if d.Action == "merge_github" {
		fmt.Println("  Review merge · vibeq pr merge", d.ParentID, d.ReviewURL, d.TargetCommit, d.Candidate)
	}
}

func respond(st *store.Store, repo, command string, args []string) error {
	message := command == "reply" || command == "request-changes"
	if message && (len(args) < 2 || strings.TrimSpace(strings.Join(args[1:], " ")) == "") {
		return fmt.Errorf("usage: vibeq %s <decision> <message>", command)
	}
	if len(args) == 0 || !message && command != "propose" && len(args) != 1 {
		return fmt.Errorf("usage: vibeq %s <decision>", command)
	}
	snap, err := st.Snapshot()
	if err != nil {
		return err
	}
	engine.RefreshFixTargets(repo, snap)
	for _, d := range snap.Inbox() {
		if d.ID != args[0] {
			continue
		}
		if command == "request-changes" {
			if d.Kind != "merge" {
				return fmt.Errorf("choose a local change waiting for merge approval")
			}
			if err := st.RequestLocalRevision(d, strings.Join(args[1:], " ")); err != nil {
				return err
			}
			fmt.Println("Requested changes to", d.ParentID)
			return nil
		}
		if d.Kind == "publish" || d.Kind == "pull_request" {
			if d.Action != command || command != "publish" && command != "verify" {
				return fmt.Errorf("review this GitHub decision separately. The next action is %s", d.Action)
			}
			if err := st.RespondPublication(d); err != nil {
				return err
			}
			fmt.Println("Queued", command, "for", d.ParentID)
			return nil
		}
		if command == "publish" || command == "verify" {
			return fmt.Errorf("choose a GitHub %s decision", command)
		}
		if d.Kind == "merge" {
			if command != "accept" {
				return fmt.Errorf("this item needs merge approval, not a reply")
			}
			if err := st.ApproveMerge(d); err != nil {
				return err
			}
		} else {
			for _, in := range snap.Inputs {
				if in.ID != d.RequestID {
					continue
				}
				if command == "propose" {
					err = st.RequestFix(in, strings.Join(args[1:], " "))
				} else if command == "accept" {
					err = st.AcceptDecision(in)
				} else {
					err = st.Reply(in, strings.Join(args[1:], " "))
				}
				if err != nil {
					return err
				}
				break
			}
		}
		fmt.Println("Response saved for", d.ParentID)
		return nil
	}
	return store.ErrDiscussionChanged
}

type taskBrief struct {
	Priority        string               `json:"priority"`
	Batch           *store.BatchPosition `json:"batch,omitempty"`
	Guidance        []store.Guidance     `json:"guidance,omitempty"`
	CheckNote       string               `json:"check_note,omitempty"`
	Related         []store.TaskLink     `json:"related,omitempty"`
	Prerequisites   []store.Prerequisite `json:"prerequisites,omitempty"`
	Delivery        string               `json:"delivery,omitempty"`
	Project         string               `json:"github_project,omitempty"`
	Publications    []store.Publication  `json:"publications,omitempty"`
	Assignments     []store.Assignment   `json:"assignments,omitempty"`
	Files           []string             `json:"files,omitempty"`
	FilesIncomplete bool                 `json:"files_incomplete,omitempty"`
	Reviews         []store.ReviewLink   `json:"reviews,omitempty"`
	ID              string               `json:"id"`
	Title           string               `json:"title"`
	Requester       string               `json:"requester,omitempty"`
	Branch          string               `json:"branch"`
	Assignee        string               `json:"assignee"`
	Status          string               `json:"status"`
	Stage           string               `json:"stage"`
	Progress        string               `json:"progress"`
	Outcomes        []string             `json:"outcomes,omitempty"`
	Checks          []store.CheckResult  `json:"checks,omitempty"`
	Decisions       []store.Decision     `json:"decisions"`
	Landing         string               `json:"landing_commit,omitempty"`
}

func show(st *store.Store, repo, id string, asJSON bool, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		snap, err := st.TaskSnapshot(id)
		if err != nil {
			return err
		}
		t := snap.Tasks[0]
		engine.RefreshFixTargets(repo, snap)
		decisions := snap.Inbox()
		left := time.Until(deadline)
		if left > 0 && len(decisions) == 0 && t.Status != "complete" && t.Status != "published" && t.Status != "failed" && t.Status != "backlog" && t.Status != "paused" && t.Status != "cancelled" {
			time.Sleep(min(left, 500*time.Millisecond))
			continue
		}
		b := taskBrief{Priority: t.Priority, Reviews: t.Reviews, ID: id, Title: oneLine(t.Prompt), Requester: t.Requester, Branch: t.TargetBranch, Assignee: t.Assignee(), Status: t.Status, Stage: t.Stage(), Progress: t.Progress(), Checks: t.Checks(), Decisions: decisions, Landing: t.LandingCommit}
		b.Assignments = t.Assignments()
		b.Batch = t.Batch
		b.Related = t.Related
		b.Prerequisites = t.Prerequisites
		b.Delivery, b.Project, b.Publications = t.Delivery, t.Project, t.Publications
		const maxFiles = 20
		for _, change := range snap.Changes(t) {
			files, err := gitx.ChangedFiles(repo, change.Base, change.Commit)
			if err != nil {
				b.FilesIncomplete = true
				continue
			}
			for _, file := range files {
				if len(b.Files) == maxFiles {
					b.FilesIncomplete = true
					break
				}
				if change.Label != "" {
					file = change.Label + " · " + file
				}
				b.Files = append(b.Files, file)
			}
			if len(b.Files) == maxFiles && b.FilesIncomplete {
				break
			}
		}
		b.Outcomes = t.Outcomes()
		b.Guidance, b.CheckNote = t.Guidance(), t.CheckLimit()
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(b)
		}
		fmt.Printf("%s  %s · %s · %s\n%s · %s\n", b.ID, b.Title, b.Branch, b.Assignee, b.Stage, b.Progress)
		if b.Priority != "normal" {
			fmt.Println("Priority", b.Priority)
		}
		if b.Requester != "" {
			fmt.Println("From", b.Requester)
		}
		if b.Batch != nil {
			fmt.Printf("Batch %s · %d of %d\n", b.Batch.ID, b.Batch.Position, b.Batch.Size)
			if b.Batch.Success != "" {
				fmt.Println("Goal ·", safePatch(b.Batch.Success))
			}
		}
		for _, p := range b.Prerequisites {
			fmt.Println("After", p.ID, "·", p.Title, "·", p.Status)
		}
		for _, p := range b.Related {
			fmt.Println(p.Label(), p.ID, "·", safePatch(p.Title), "·", p.Status)
		}
		for _, part := range b.Assignments {
			by := part.Key + " · " + part.Assignee + " · " + part.Status
			if len(part.DependsOn) > 0 {
				by += " · after " + strings.Join(part.DependsOn, ", ")
			}
			fmt.Println(by)
			fmt.Println(" ", oneLine(part.Deliverable))
		}
		for _, file := range b.Files {
			fmt.Println(file)
		}
		if b.FilesIncomplete {
			fmt.Println("Some file changes are omitted or unavailable.")
		}
		for _, line := range b.Outcomes {
			fmt.Println(safePatch(line))
		}
		for _, g := range b.Guidance {
			if g.Note != "" {
				fmt.Println("Note ·", safePatch(g.Label()+g.Note))
			}
			if g.Try != "" {
				fmt.Println("Try it ·", safePatch(g.Label()+g.Try))
			}
		}
		if checks := t.CheckSummary(); checks != "" {
			fmt.Println(checks)
			for _, c := range b.Checks {
				fmt.Println(" ", c.Result(), "·", safePatch(c.Description()))
			}
		}
		if b.CheckNote != "" {
			fmt.Println(b.CheckNote)
		}
		if b.Landing != "" {
			fmt.Println("Landed locally", b.Landing)
		}
		for _, pr := range t.Reviews {
			if pr.GitHub != nil {
				fmt.Println(pr.SearchText())
				for _, item := range pr.GitHub.Feedback {
					fmt.Println(" ", item.Author, item.File, "·", item.Body)
				}
			} else {
				fmt.Println("PR · reported", pr.State, "·", pr.URL)
			}
			if pr.SyncError != "" {
				fmt.Println(" ", pr.SyncError)
			}
		}
		for _, d := range decisions {
			printDecision(d)
		}
		return nil
	}
}

func safePatch(patch string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return '�'
		}
		return r
	}, patch)
}
