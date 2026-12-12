package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"vibeq/internal/config"
	"vibeq/internal/engine"
	"vibeq/internal/store"
)

func assistants(st *store.Store, repo string, asJSON bool) error {
	cfg, err := config.Load(repo)
	if err != nil {
		return err
	}
	calls, err := st.ActiveCalls("")
	if err != nil {
		return err
	}
	loads := engine.AssistantLoads(engine.ProjectAssistants(cfg), cfg.AssistantLimits, calls)
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(struct {
			Parallel   int                    `json:"parallel_tasks"`
			Assistants []engine.AssistantLoad `json:"assistants"`
		}{cfg.ParallelTasks, loads})
	}
	fmt.Printf("Project limit · %d parallel tasks\n", cfg.ParallelTasks)
	for _, a := range loads {
		label := "no extra call limit"
		if a.Parallel > 0 {
			label = fmt.Sprintf("up to %d at once", a.Parallel)
		}
		fmt.Printf("%s · %d running · %d waiting · %s · %d min per call\n", safePatch(a.Name), a.Running, a.Waiting, label, a.Minutes)
		for _, c := range a.Calls {
			state := "waiting since " + c.QueuedAt
			if !c.Waiting() {
				state = fmt.Sprintf("started %s · %d min limit", c.StartedAt, c.Minutes)
			}
			fmt.Printf("  %s · %s · %s\n", c.Task, safePatch(c.Step), state)
		}
	}
	return nil
}
