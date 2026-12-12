package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/store"
)

// Submit queues a prompt in the selected mode.
func Submit(repo, branch, prompt, check, mode string) (string, error) {
	return SubmitRequest(repo, Request{Branch: branch, Prompt: prompt, Check: check, Mode: mode})
}

// Request describes a human or bot submission. Requester is a display
// label supplied by a trusted local caller, not an authenticated identity.
type Request struct {
	Priority                     string `json:",omitempty"`
	BotScope                     string `json:",omitempty"`
	BotProject                   string `json:"-"` // Checked against the same origin saved on the task.
	Branch, Prompt, Check, Mode  string
	Requester, RequestID, Assign string
	Backlog                      bool
	Delivery                     string   `json:",omitempty"`
	FollowUp                     string   `json:",omitempty"`
	After                        []string `json:",omitempty"`
}

func SubmitRequest(repo string, request Request) (string, error) {
	request, err := normalizeRequest(request)
	if err != nil {
		return "", err
	}
	top, err := gitx.Top(repo)
	if err != nil {
		return "", err
	}
	if err := config.EnsureStorage(top); err != nil {
		return "", err
	}
	st, err := store.Open(top)
	if err != nil {
		return "", err
	}
	defer st.Close()
	var hash string
	if request.RequestID != "" {
		encoded, _ := json.Marshal(request)
		hash = store.Hash(string(encoded))
		if id, err := st.RequestID(request.Requester, request.RequestID, hash); err != nil || id != "" {
			return id, err
		}
	}
	if request.Prompt == "" {
		return "", fmt.Errorf("prompt is empty")
	}
	t, err := prepareTarget(top, st, request)
	if err != nil {
		return "", err
	}
	parent, err := t.card(t.request.Prompt, request.Assign)
	if err != nil {
		return "", err
	}
	return st.SubmitParent(parent, request.RequestID, hash, request.After...)
}

func normalizeRequest(request Request) (Request, error) {
	mode, err := config.ParseMode(request.Mode)
	if err != nil {
		return Request{}, err
	}
	request.Prompt = strings.TrimSpace(request.Prompt)
	request.Check = strings.TrimSpace(request.Check)
	request.Mode = mode
	priority, err := store.Priority(request.Priority)
	if err != nil {
		return Request{}, err
	}
	request.Priority = priority
	if priority == "normal" {
		request.Priority = ""
	}
	request.After = slices.Clone(request.After)
	for i, id := range request.After {
		request.After[i] = strings.TrimSpace(id)
		if request.After[i] == "" {
			return Request{}, fmt.Errorf("choose a task to wait for")
		}
	}
	slices.Sort(request.After)
	request.After = slices.Compact(request.After)
	request.FollowUp = strings.TrimSpace(request.FollowUp)
	if request.Delivery == "local" && request.FollowUp == "" {
		request.Delivery = ""
	}
	request.Requester = strings.TrimSpace(request.Requester)
	request.RequestID = strings.TrimSpace(request.RequestID)
	if len(request.Requester) > 100 || strings.IndexFunc(request.Requester, unicode.IsControl) != -1 {
		return Request{}, fmt.Errorf("choose a short, single-line requester name")
	}
	if request.RequestID != "" && (request.Requester == "" || len(request.RequestID) > 256) {
		return Request{}, fmt.Errorf("include --from and a request ID of at most 256 bytes")
	}
	if request.BotScope != "" {
		if request.RequestID == "" || len(request.BotScope) != 64 || mode == config.VibeMax || request.Check != "" || request.Priority != "" || request.Branch == "" {
			return Request{}, fmt.Errorf("use a configured connector with a branch, request ID and checked work mode")
		}
		request.RequestID = "mcp/" + store.Hash(request.BotScope+"\x00"+request.RequestID)
	}
	return request, nil
}

// A single request and every card in a batch share exactly the same
// destination, assignment validation and saved execution settings.
type target struct {
	request               Request
	branch, base, project string
	cfg                   config.Config
}

func prepareTarget(top string, st *store.Store, request Request) (target, error) {
	branch := request.Branch
	cfg, err := config.Load(top)
	if err != nil {
		return target{}, err
	}
	var original store.Parent
	if request.FollowUp != "" {
		original, err = st.GetParent(request.FollowUp)
		if err != nil {
			return target{}, fmt.Errorf("choose an existing request to follow up on")
		}
		if request.Delivery == "local" && !original.Hosted() {
			request.Delivery = ""
		}
		if branch != "" && branch != original.TargetBranch || request.Delivery != "" && request.Delivery != original.Delivery {
			return target{}, fmt.Errorf("follow-ups use the original branch and delivery choice. Start a separate request to change them")
		}
		request.Delivery = original.Delivery
		branch = original.TargetBranch
		title, _, _ := strings.Cut(strings.TrimSpace(original.Prompt), "\n")
		request.Prompt += "\nFollow-up to " + original.ID + " · " + title
	}
	if branch == "" {
		branch, err = gitx.CurrentBranch(top)
		if err != nil {
			branches, berr := gitx.Branches(top)
			if berr != nil || len(branches) == 0 {
				return target{}, fmt.Errorf("could not choose a target branch")
			}
			branch = branches[0]
		}
	}
	if err := gitx.BranchExists(top, branch); err != nil {
		return target{}, err
	}
	base, err := gitx.RevParse(top, "refs/heads/"+branch)
	if err != nil {
		return target{}, err
	}
	if err := cfg.ApplyTeam(); err != nil {
		return target{}, err
	}
	var project string
	switch request.Delivery {
	case "":
	case store.DeliverReview, store.DeliverGitHub:
		origin, err := gitx.GitHubOrigin(top)
		if err != nil {
			return target{}, err
		}
		project = origin.Project
		if original.ID != "" && !strings.EqualFold(original.Project, project) {
			return target{}, fmt.Errorf("the original request belongs to a different GitHub project")
		}
		if request.BotScope != "" {
			if !strings.EqualFold(project, request.BotProject) {
				return target{}, fmt.Errorf("the bot's GitHub project changed")
			}
			project = request.BotProject
		}
		// A review request is independent of the legacy shared-branch
		// push and automatic local delivery settings.
		cfg.AutoMerge = false
		cfg.Remote = config.Remote{}
	default:
		return target{}, fmt.Errorf("choose local, review or github for delivery")
	}
	if request.BotScope != "" {
		// Delegation never turns on merge or remote-push permissions.
		cfg.AutoMerge = false
		cfg.Remote = config.Remote{}
		if cfg.ConflictPolicy == "rework" {
			cfg.ConflictPolicy = "needs_input"
		}
	}
	if len(cfg.Commands.Work) == 0 {
		return target{}, fmt.Errorf("config commands.work is required")
	}
	if request.Mode != config.VibeMax && (len(cfg.Commands.Review) == 0 || (len(cfg.Commands.Acceptance) == 0 && request.Check == "")) {
		return target{}, fmt.Errorf("config commands.work, commands.review, and commands.acceptance are required")
	}
	return target{request, branch, base, project, cfg}, nil
}

func (t target) card(prompt, assign string) (store.Parent, error) {
	request, cfg := t.request, t.cfg
	request.Prompt, request.Assign = prompt, assign
	if request.Assign != "" && request.Assign != "auto" && !cfg.HasProfile(request.Assign) {
		return store.Parent{}, fmt.Errorf("unknown work profile %q; choose an assistant in /assign", request.Assign)
	}
	cfg.Assignment = request.Assign
	raw, err := json.Marshal(cfg)
	if err != nil {
		return store.Parent{}, err
	}
	status := "queued"
	if request.Backlog {
		status = "backlog"
	}
	profile := cfg.Profile.Name
	if cfg.Assignment != "" && cfg.Assignment != "auto" {
		profile = cfg.Assignment
	}
	return store.Parent{
		BotScope:       request.BotScope,
		Priority:       request.Priority,
		FollowUp:       request.FollowUp,
		ID:             store.NewID(),
		Requester:      request.Requester,
		Delivery:       request.Delivery,
		Project:        t.project,
		Prompt:         request.Prompt,
		Mode:           request.Mode,
		TargetBranch:   t.branch,
		Status:         status,
		Profile:        profile,
		BaseCommit:     t.base,
		ConfigSnapshot: string(raw),
		SubmittedCheck: &request.Check,
	}, nil
}

func StartSaved(repo, id string) error {
	st, err := store.Open(repo)
	if err != nil {
		return err
	}
	defer st.Close()
	task, err := st.GetParent(id)
	if err != nil {
		return err
	}
	if task.Status != "backlog" {
		return fmt.Errorf("task %s is not in the backlog", id)
	}
	return Manage(st, repo, task, store.QueueChange{Action: "start"})
}

// The planning, work and delivery worktrees may start at different tips.
// Check each independently in case a prerequisite was removed in between.
func checkTaskDependencies(st *store.Store, repo, id, tip string) error {
	commits, err := st.RequiredRevisions(id)
	if err != nil {
		return err
	}
	for _, commit := range commits {
		if ok, err := gitx.IsAncestor(repo, commit, tip); err != nil || !ok {
			return fmt.Errorf("the branch no longer includes the required change %s. Check its history before retrying", commit)
		}
	}
	return nil
}
