package store

import "vibeq/internal/config"

const UnknownModel = "Unknown model"

// AddUsage records a provider's final report once per invocation, including
// invocations that return a failing verdict or a plan for user discussion.
func (s *Store) AddUsage(parent string, usage map[string]int64) error {
	if len(usage) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for model, count := range usage {
		if count < 0 {
			continue
		}
		if model == "" {
			model = UnknownModel
		}
		_, err = tx.Exec(`INSERT INTO task_model_tokens(parent_id,model,tokens) VALUES(?,?,?)
            ON CONFLICT(parent_id,model) DO UPDATE SET tokens=tokens+excluded.tokens`, parent, model, count)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) taskUsage() (map[string]map[string]int64, error) {
	rows, err := s.db.Query(`SELECT parent_id, model, tokens FROM task_model_tokens`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	usage := map[string]map[string]int64{}
	for rows.Next() {
		var parent, model string
		var count int64
		if err := rows.Scan(&parent, &model, &count); err != nil {
			return nil, err
		}
		if usage[parent] == nil {
			usage[parent] = map[string]int64{}
		}
		usage[parent][model] = count
	}
	return usage, rows.Err()
}

// Historical and custom commands report a single token count on the phase.
// Use the assignment saved at submission only for phases with a known model.
func (task *Task) includePhaseTokens() {
	var cfg *config.Config
	add := func(phases []PhaseAttempt, profile, workModel string) {
		for _, p := range phases {
			if p.Tokens == nil || *p.Tokens < 0 {
				continue
			}
			if cfg == nil {
				snapshot, _ := config.Parse(task.ConfigSnapshot)
				cfg = &snapshot
			}
			if workModel == "" {
				if profile == cfg.Profile.Name || profile == "" {
					workModel = cfg.Profile.Model
				}
				for _, pr := range cfg.Profiles {
					if pr.Name == profile {
						workModel = pr.Model
						break
					}
				}
			}
			model := ""
			switch p.Phase {
			case "work":
				model = workModel
			case "rework":
				model = cfg.Team.Worker(profile, true).Model
				if model == "" && len(cfg.Commands.Rework) == 0 {
					model = workModel
				}
			case "model_review", "conflict_review":
				model = cfg.Team.For("review").Model
			}
			if model == "" {
				model = UnknownModel
			}
			if task.ModelTokens == nil {
				task.ModelTokens = map[string]int64{}
			}
			task.ModelTokens[model] += int64(*p.Tokens)
		}
	}
	add(task.Phases, task.Profile, "")
	for _, sub := range task.Subtasks {
		add(sub.Phases, sub.Profile, sub.Model)
	}
}
