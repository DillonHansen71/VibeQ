package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

// Expose the same defaults as the TUI. Each positional argument is
// literal task text. Reading a list requires an explicit --stdin.
func submitBatch(repo string, args []string) error {
	fs := flag.NewFlagSet("batch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var b engine.Batch
	r := &b.Common
	fs.StringVar(&r.Mode, "mode", config.Vibes, "planning mode")
	fs.StringVar(&r.Branch, "branch", "", "target branch")
	fs.StringVar(&r.Priority, "priority", "normal", "high, normal or low")
	fs.StringVar(&r.Assign, "assign", "", "choose project, auto or a configured role")
	fs.StringVar(&r.Delivery, "deliver", "", "local, review or github")
	fs.StringVar(&r.Requester, "from", "", "requester")
	fs.StringVar(&r.RequestID, "request-id", "", "retry key for this entire batch")
	fs.BoolVar(&r.Backlog, "backlog", false, "save for later")
	fs.BoolVar(&b.Ordered, "ordered", false, "wait for each preceding merge")
	fs.BoolVar(&b.ProjectMerge, "project-merge", false, "use the project's usual local merge and publishing settings")
	fs.Func("after", "prerequisite task ID", func(value string) error { r.After = append(r.After, strings.Split(value, ",")...); return nil })
	asJSON := fs.Bool("json", false, "structured results")
	read := fs.Bool("stdin", false, "read one list from standard input")
	preview := fs.Bool("preview", false, "review without creating any tasks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *read {
		if fs.NArg() != 0 {
			return errors.New("supply a list on standard input or individual request arguments")
		}
		const maxInput = 1 << 20
		data, err := io.ReadAll(io.LimitReader(os.Stdin, maxInput+1))
		if err != nil {
			return err
		}
		if len(data) > maxInput {
			return errors.New("choose a list up to 1 MiB")
		}
		b.Items = engine.SplitRequests(string(data))
	} else {
		for _, arg := range fs.Args() {
			b.Items = append(b.Items, engine.BatchItem{Description: arg})
		}
	}
	if *preview {
		p, err := engine.PreviewBatch(repo, b)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(p)
		}
		fmt.Printf("Preview · %d requests · %s · %s · %s\n", len(p.Items), safePatch(p.Branch), p.Mode, p.Delivery)
		fmt.Println(p.Checks, "·", p.Merge, "· Priority", p.Priority)
		if p.Backlog {
			fmt.Println("Save for later")
		}
		for _, item := range p.Items {
			fmt.Printf("%d  %s\n   %s · %s\n", item.Number, safePatch(oneLine(item.Description)), safePatch(item.By), item.Reason)
			if len(item.After) > 0 {
				fmt.Println("   Start after merge of", item.After)
			}
			if item.Duplicate > 0 {
				fmt.Println("   Repeats request", item.Duplicate)
			}
			if item.Existing != "" {
				fmt.Println("   Already open", item.Existing)
			}
			if len(item.Overlap) > 0 {
				fmt.Println("   Possible overlap with", item.Overlap)
			}
			if len(item.Similar) > 0 {
				fmt.Println("   Similar open requests:", strings.Join(item.Similar, ", "))
			}
		}
		return nil
	}
	result, err := engine.SubmitBatch(repo, b, "")
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	fmt.Println("Batch", result.ID)
	for i, id := range result.Tasks {
		fmt.Printf("%d  %s\n", i+1, id)
	}
	return nil
}

func batchCommand(repo, command string, args []string) error {
	if command == "batch" {
		return submitBatch(repo, args)
	}
	if len(args) != 1 {
		return errors.New("usage: vibeq start-batch <batch-id>")
	}
	n, err := engine.StartBatch(repo, args[0])
	if err == nil {
		fmt.Printf("Started %d saved requests\n", n)
	}
	return err
}

var errUnknownBatch = errors.New("batch not found. Use vibeq batches to find the batch ID")

type batchSummary struct {
	ID        string              `json:"batch_id"`
	Title     string              `json:"title"`
	Branch    string              `json:"branch"`
	Requester string              `json:"requester,omitempty"`
	Created   string              `json:"created_at"`
	Counts    store.RequestCounts `json:"counts"`
	Cards     []batchCard         `json:"cards,omitempty"`
}

type batchCard struct {
	ID        string `json:"task_id"`
	Position  int    `json:"batch_position"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Progress  string `json:"progress"`
	Assignee  string `json:"assignee"`
	Decisions int    `json:"decision_count"`
}

func printBatches(st *store.Store, batch string, asJSON bool) error {
	snap, err := st.BatchCards(context.Background(), batch)
	if err != nil {
		return err
	}
	counts := snap.DecisionCounts()
	groups := snap.BatchGroups(counts)
	if len(groups) == 0 && batch != "" {
		return errUnknownBatch
	}
	out := make([]batchSummary, 0, len(groups))
	for _, g := range groups {
		first := g.Tasks[0]
		item := batchSummary{ID: g.ID, Title: oneLine(first.Prompt), Branch: first.TargetBranch, Requester: first.Requester, Created: first.CreatedAt, Counts: g.RequestCounts}
		if !asJSON {
			fmt.Printf("%s · %s · %s", g.ID, safePatch(first.TargetBranch), safePatch(item.Title))
			if g.Total > 1 {
				fmt.Printf(" + %d more", g.Total-1)
			}
			if first.Requester != "" {
				fmt.Print(" · ", safePatch(first.Requester))
			}
			word := "decisions"
			if g.Decisions == 1 {
				word = "decision"
			}
			fmt.Printf("\n  %d/%d done · %d saved · %d paused · %d cancelled · %d %s\n", g.Done, g.Total-g.Cancelled, g.Saved, g.Paused, g.Cancelled, g.Decisions, word)
		}
		if batch != "" {
			for _, t := range g.Tasks {
				card := batchCard{ID: t.ID, Position: t.Batch.Position, Title: oneLine(t.Prompt), Status: t.Status, Progress: t.Progress(), Assignee: t.Assignee(), Decisions: counts[t.ID]}
				item.Cards = append(item.Cards, card)
				if !asJSON {
					fmt.Printf("%2d  %s · %s · %s · %s\n", card.Position, card.ID, safePatch(card.Title), safePatch(card.Progress), safePatch(card.Assignee))
				}
			}
			if !asJSON && g.Decisions > 0 {
				fmt.Println("Review decisions · vibeq inbox --batch", g.ID)
			}
		}
		out = append(out, item)
	}
	if asJSON {
		if batch != "" {
			return json.NewEncoder(os.Stdout).Encode(out[0])
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	if len(out) == 0 {
		fmt.Println("No batches yet. Paste a list into /batch in VibeQ to get started.")
	}
	return nil
}
