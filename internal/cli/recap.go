package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"vibeq/internal/store"
)

// CLI and TUI share one reading position. A bot that follows events has
// its own cursor and never advances this one.
func readRecap(st *store.Store, fs *flag.FlagSet, asJSON *bool, args []string) error {
	p, err := st.ReadingPosition()
	if err != nil {
		return err
	}
	after := fs.Int64("after", p.Seen, "read updates after a specific cursor")
	mark := fs.Int64("mark-seen", 0, "acknowledge through this cursor")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: vibeq recap [--json] [--after cursor | --mark-seen cursor]")
	}
	var markSet, afterSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "mark-seen":
			markSet = true
		case "after":
			afterSet = true
		}
	})
	if markSet {
		if afterSet {
			return fmt.Errorf("choose either --after or --mark-seen")
		}
		if err := st.MarkSeen(*mark); err != nil {
			return err
		}
		pos, err := st.ReadingPosition()
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(pos)
		}
		fmt.Printf("Marked seen through %d. Open decisions stay in the inbox.\n", pos.Seen)
		return nil
	}
	recap, err := st.RecapAfter(*after)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(recap)
	}
	if len(recap.Updates) == 0 {
		fmt.Println("No new activity. Use vibeq inbox for outstanding decisions.")
		return nil
	}
	fmt.Printf("Since I left · Requests %d · Decisions %d · Finished %d\n", len(recap.Updates), recap.Decisions, recap.Finished)
	for _, r := range recap.Updates {
		fmt.Printf("%s · %s · %s · %s\n", r.ID, safePatch(r.Title), safePatch(r.Branch), safePatch(r.Progress))
		fmt.Println(" ", safePatch(strings.Join(strings.Fields(r.Highlight()), " ")))
		for _, d := range r.Decisions {
			fmt.Printf("  %s · %s\n", d.Kind, d.ID)
		}
	}
	fmt.Printf("To mark these updates as seen, use vibeq recap --mark-seen %d\n", recap.Cursor)
	return nil
}
