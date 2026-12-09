package config

import (
	"encoding/json"
	"fmt"
	"os"

	"vibeq/internal/paths"
)

// ParallelTasks applies to the live project queue. AutoMerge is captured
// when a task is submitted, along with its mode and validation settings.
type QueueSettings struct {
	ParallelTasks int  `json:"parallel_tasks"`
	AutoMerge     bool `json:"auto_merge"`
}

func DefaultQueue() QueueSettings {
	return QueueSettings{ParallelTasks: 2, AutoMerge: true}
}

func ReadQueue(repo string) (QueueSettings, error) {
	settings := DefaultQueue()
	b, err := os.ReadFile(paths.Config(repo))
	if os.IsNotExist(err) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	if err = json.Unmarshal(b, &settings); err != nil {
		return settings, err
	}
	if settings.ParallelTasks < 1 {
		return settings, fmt.Errorf("parallel_tasks must be at least 1")
	}
	return settings, nil
}

func SaveParallel(repo string, n int) error {
	if n < 1 {
		return fmt.Errorf("choose at least one task")
	}
	return editSettings(repo, func(fields map[string]json.RawMessage) error {
		value, err := json.Marshal(n)
		fields["parallel_tasks"] = value
		return err
	})
}

func SaveAutoMerge(repo string, auto bool) error {
	return editSettings(repo, func(fields map[string]json.RawMessage) error {
		value, err := json.Marshal(auto)
		fields["auto_merge"] = value
		return err
	})
}
