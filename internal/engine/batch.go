package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

const MaxBatchSize = 50

// After uses one-based positions in this list. AfterTasks uses existing
// project IDs for one card. Request.After applies to the whole batch.
type BatchItem struct {
	Description string   `json:"description"`
	Success     string   `json:"success,omitempty"`
	Assignee    string   `json:"assignee,omitempty"`
	After       []int    `json:"after,omitempty"`
	AfterTasks  []string `json:"after_tasks,omitempty"`
}

func (item BatchItem) Prompt() string {
	if item.Success == "" {
		return item.Description
	}
	return item.Description + "\nSuccess looks like this\n" + item.Success
}

type Batch struct {
	Common       Request
	Items        []BatchItem
	Ordered      bool
	ProjectMerge bool
}

type PlannedItem struct {
	BatchItem
	Number    int      `json:"number"`
	By        string   `json:"by"`
	Reason    string   `json:"reason"`
	Duplicate int      `json:"duplicate_of,omitempty"`
	Existing  string   `json:"already_open,omitempty"`
	Overlap   []int    `json:"possible_overlap,omitempty"`
	Similar   []string `json:"similar_open_tasks,omitempty"`
}

type BatchPreview struct {
	Priority    string        `json:"priority"`
	Branch      string        `json:"branch"`
	Mode        string        `json:"mode"`
	Delivery    string        `json:"delivery"`
	Project     string        `json:"github_project,omitempty"`
	Backlog     bool          `json:"backlog"`
	Checks      string        `json:"checks"`
	Merge       string        `json:"merge"`
	Parallel    int           `json:"parallel_tasks"`
	Items       []PlannedItem `json:"items"`
	Fingerprint string        `json:"-"`
}

func (b Batch) normalized() (Batch, error) {
	if len(b.Items) < 1 || len(b.Items) > MaxBatchSize {
		return b, fmt.Errorf("choose 1–%d requests for this batch", MaxBatchSize)
	}
	b.Common.Mode = cmp.Or(b.Common.Mode, config.Vibes)
	common, err := normalizeRequest(b.Common)
	if err != nil {
		return b, err
	}
	if common.FollowUp != "" || common.Prompt != "" {
		return b, errors.New("include the description on each card")
	}
	b.Common = common
	b.Items = slices.Clone(b.Items)
	for i, item := range b.Items {
		item.Description = strings.TrimSpace(item.Description)
		item.Success = strings.TrimSpace(item.Success)
		item.Assignee = strings.TrimSpace(cmp.Or(item.Assignee, common.Assign))
		prompt := item.Prompt()
		if len(item.Description) == 0 || len(prompt) > 16000 || !utf8.ValidString(prompt) || strings.ContainsRune(prompt, 0) {
			return b, fmt.Errorf("request %d needs a description of up to 16,000 bytes including the goal", i+1)
		}
		item.After = slices.Clone(item.After)
		if i > 0 && b.Ordered {
			item.After = append(item.After, i)
		}
		slices.Sort(item.After)
		item.After = slices.Compact(item.After)
		for _, prior := range item.After {
			if prior < 1 || prior > i {
				return b, fmt.Errorf("request %d can only wait for earlier cards", i+1)
			}
		}
		item.AfterTasks = slices.Clone(item.AfterTasks)
		for j, id := range item.AfterTasks {
			item.AfterTasks[j] = strings.TrimSpace(id)
			if item.AfterTasks[j] == "" {
				return b, fmt.Errorf("request %d needs a valid task to wait for", i+1)
			}
		}
		slices.Sort(item.AfterTasks)
		item.AfterTasks = slices.Compact(item.AfterTasks)
		b.Items[i] = item
	}
	return b, nil
}

type batchPlan struct {
	preview BatchPreview
	entries []store.BatchEntry
	hash    string
}

// PreviewBatch performs the same validation and assignment as submission
// without queuing work or invoking any AI tools.
func PreviewBatch(repo string, b Batch) (BatchPreview, error) {
	p, _, err := planBatch(repo, b, false, "")
	return p.preview, err
}

// The optional fingerprint is for an interactive review. Decline a stale
// confirmation if the caller would be saving different settings or cards.
func SubmitBatch(repo string, b Batch, reviewed string) (store.BatchReceipt, error) {
	_, receipt, err := planBatch(repo, b, true, reviewed)
	return receipt, err
}

func planBatch(repo string, b Batch, save bool, reviewed string) (batchPlan, store.BatchReceipt, error) {
	var plan batchPlan
	var receipt store.BatchReceipt
	b, err := b.normalized()
	if err != nil {
		return plan, receipt, err
	}
	top, err := gitx.Top(repo)
	if err != nil {
		return plan, receipt, err
	}
	if err := config.EnsureStorage(top); err != nil {
		return plan, receipt, err
	}
	st, err := store.Open(top)
	if err != nil {
		return plan, receipt, err
	}
	defer st.Close()
	common := b.Common
	raw, err := json.Marshal(b)
	if err != nil {
		return plan, receipt, err
	}
	plan.hash = store.Hash("batch\n" + string(raw))
	if save && common.RequestID != "" {
		if saved, err := st.BatchByKey(common.Requester, common.RequestID, plan.hash); err != nil || saved.ID != "" {
			return plan, saved, err
		}
	}
	t, err := prepareTarget(top, st, common)
	if err != nil {
		return plan, receipt, err
	}
	if !b.ProjectMerge || common.BotScope != "" || common.Delivery != "" {
		t.cfg.AutoMerge = false
		t.cfg.Remote = config.Remote{}
	}
	open, err := st.OpenPrompts(t.branch, t.project, common.BotScope)
	if err != nil {
		return plan, receipt, err
	}
	plan.preview = t.suggest(b, open)
	for i, item := range plan.preview.Items {
		parent, err := t.card(item.Prompt(), item.Assignee)
		if err != nil {
			return plan, receipt, fmt.Errorf("request %d: %w", i+1, err)
		}
		deps := slices.Concat(common.After, item.AfterTasks)
		for _, prior := range item.After {
			deps = append(deps, plan.entries[prior-1].Task.ID)
		}
		plan.entries = append(plan.entries, store.BatchEntry{Task: parent, After: deps, Success: item.Success})
	}
	visible, err := json.Marshal(plan.preview)
	if err != nil {
		return plan, receipt, err
	}
	plan.preview.Fingerprint = store.Hash(plan.hash + "\n" + string(visible) + "\n" + plan.entries[0].Task.ConfigSnapshot)
	if !save {
		return plan, receipt, nil
	}
	if reviewed != "" && plan.preview.Fingerprint != reviewed {
		return plan, receipt, errors.New("these requests or settings changed. Review the batch again")
	}
	receipt, err = st.SubmitBatch(plan.entries, common.RequestID, plan.hash)
	return plan, receipt, err
}

func StartBatch(repo, id string) (int, error) {
	if err := config.EnsureStorage(repo); err != nil {
		return 0, err
	}
	st, err := store.Open(repo)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	batch, err := st.Batch(id)
	if err != nil {
		return 0, errors.New("choose a batch from this project")
	}
	p, err := st.GetParent(batch.Tasks[0])
	if err != nil {
		return 0, err
	}
	base, err := gitx.RevParse(repo, "refs/heads/"+p.TargetBranch)
	if err != nil {
		return 0, fmt.Errorf("check the target branch %s before starting this batch", p.TargetBranch)
	}
	return st.StartBatch(id, p.TargetBranch, base)
}
