package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func printOverlaps(st *store.Store, repo, id string, asJSON bool) error {
	snap, err := st.Snapshot()
	if err != nil {
		return err
	}
	if id != "" && !slices.ContainsFunc(snap.Tasks, func(t store.Task) bool { return t.ID == id }) {
		return fmt.Errorf("could not find request %q", id)
	}
	report := engine.SharedFiles(repo, snap, id)
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	fmt.Printf("Compared %d pending changes across this project\n", report.Compared)
	if report.Incomplete > 0 || report.Truncated {
		fmt.Printf("Partial results · %d unavailable or incomplete changes", report.Incomplete)
		if report.Truncated {
			fmt.Print(" · file limit reached")
		}
		fmt.Println()
	}
	if len(report.Files) == 0 {
		fmt.Println("No shared files found in the available changes")
		return nil
	}
	fmt.Println("Edits to the same file can still merge cleanly.")
	for _, file := range report.Files {
		dest := "Local"
		if file.Project != "" {
			dest = "GitHub · " + file.Project
		}
		fmt.Printf("%q · %s → %s\n", file.File, safePatch(dest), safePatch(file.Branch))
		for _, e := range file.Edits {
			label := e.TaskID
			if e.PartID != "" {
				label += "/" + e.PartID
			}
			if e.Assistant != "" {
				label += " · " + e.Assistant
			}
			label += " · " + e.Label()
			if e.ReviewURL != "" {
				label += " · " + e.ReviewURL
			}
			fmt.Println("  " + safePatch(strings.Join(strings.Fields(label), " ")))
		}
	}
	return nil
}
