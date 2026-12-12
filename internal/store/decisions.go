package store

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
)

// A Decision is one item that a person can act on now. A routed task can
// have several questions and ready changes at the same time. ID identifies
// the displayed turn or candidate, not just the task that owns it.
type Decision struct {
	Dependents   []string      `json:"dependents,omitempty"`
	Unblocks     []string      `json:"unblocks,omitempty"`
	Conflict     *ConflictInfo `json:"conflict,omitempty"`
	Requester    string        `json:"requester,omitempty"`
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	ParentID     string        `json:"parent_id"`
	Title        string        `json:"title"`
	Branch       string        `json:"branch"`
	Project      string        `json:"github_project,omitempty"`
	ReviewURL    string        `json:"review_url,omitempty"`
	SubtaskID    string        `json:"subtask_id,omitempty"`
	SubtaskKey   string        `json:"subtask_key,omitempty"`
	RequestID    string        `json:"request_id,omitempty"`
	Message      string        `json:"message"`
	Proposal     string        `json:"proposal,omitempty"`
	Action       string        `json:"action,omitempty"`
	Candidate    string        `json:"candidate,omitempty"`
	TargetCommit string        `json:"target_commit,omitempty"`
	WaitingFrom  string        `json:"waiting_from"`
}

func (sub Subtask) AwaitingMerge() bool {
	return sub.Status == "merge_pending" && !sub.NeedsInput && !sub.Held && !sub.MergeRequested
}

func (t Task) AwaitingMerge() bool {
	return len(t.Subtasks) == 0 && t.Status == "merge_pending" && !t.NeedsInput && !t.MergeRequested
}

func (in InputRequest) AwaitingReply() bool {
	return in.Status == "open" && in.LastTurn().Role != "user"
}

func (in InputRequest) Question() string {
	if in.FixNotice != "" {
		return in.FixNotice
	}
	if last := in.LastTurn(); last.Role == "assistant" || in.BlockedTransition == "conflict_fix" && last.Role == "notice" {
		if strings.HasPrefix(in.Summary, limitReached) && !strings.Contains(last.Message, limitReached) {
			return in.Summary + " " + last.Message
		}
		return last.Message
	}
	return in.PlainQuestion()
}

// Inbox is shared by the terminal and local integrations. Exclude work the
// worker already owns, including a message awaiting the assistant's reply.
func (snap Snapshot) Inbox() []Decision {
	items := []Decision{}
	project := snap.taskImpact()
	questions := make(map[string][]InputRequest)
	for _, in := range snap.Inputs {
		if in.AwaitingReply() {
			questions[in.ParentID] = append(questions[in.ParentID], in)
		}
	}
	for _, t := range snap.Tasks {
		start := len(items)
		title, _, _ := strings.Cut(strings.TrimSpace(t.Prompt), "\n")
		base := Decision{ParentID: t.ID, Requester: t.Requester, Title: title, Branch: t.TargetBranch}
		for _, in := range questions[t.ID] {
			d := base
			d.RequestID, d.SubtaskID, d.WaitingFrom = in.ID, in.SubtaskID, in.CreatedAt
			for _, sub := range t.Subtasks {
				if sub.ID == in.SubtaskID {
					d.SubtaskKey = sub.Key
					break
				}
			}
			switch {
			case in.Phase == "plan":
				d.Kind = "plan"
			case in.BlockedTransition == "rework_plan":
				d.Kind = "repair"
			case in.Summary == "merge conflict":
				d.Kind = "conflict"
			default:
				d.Kind = "question"
			}
			d.Message = in.Question()
			if c := in.Conflict; c != nil {
				d.Conflict = c
				d.TargetCommit = c.Target
				d.Candidate = c.Candidate
				if c.Resolution != "" {
					d.Candidate = c.Resolution
				}
			}
			if last := in.LastTurn(); last.Role == "assistant" {
				d.Proposal, d.Action = last.Proposal, last.Action
			}
			if in.FixNotice != "" {
				d.Action = "propose_fix"
			}
			// A late reply must not authorize a later proposal, even when the
			// same question stays open for several rounds of conversation.
			raw, _ := json.Marshal(in)
			d.ID = Hash(string(raw))[:24]
			items = append(items, d)
		}
		addMerge := func(child, key, candidate, since string, phases []PhaseAttempt) {
			d := base
			d.Kind, d.Action = "merge", "merge"
			d.SubtaskID, d.SubtaskKey = child, key
			d.Candidate, d.WaitingFrom = candidate, since
			d.ID = Hash(strings.Join([]string{t.ID, child, candidate, since}, "/"))[:24]
			d.Message = "Review the change and approve the merge into " + t.TargetBranch + "."
			if change := RevisionNotice(phases, candidate); change != "" {
				d.Message = change + " " + d.Message
			}
			items = append(items, d)
		}
		if t.AwaitingMerge() {
			addMerge("", "", t.CandidateCommit, t.UpdatedAt, t.Phases)
		}
		for _, sub := range t.Subtasks {
			if sub.AwaitingMerge() {
				addMerge(sub.ID, sub.Key, sub.CandidateCommit, sub.UpdatedAt, sub.Phases)
			}
		}
		for _, p := range t.Publications {
			if d, ok := t.PublicationDecision(p); ok {
				items = append(items, d)
			}
		}
		if start != len(items) && (len(t.Subtasks) > 0 || len(project.waitedBy[t.ID]) > 0) {
			impact := t.combinedImpact(project)
			for i := start; i < len(items); i++ {
				d := &items[i]
				d.Dependents = impact.waitedBy[d.SubtaskID]
				d.Unblocks = impact.releases[d.SubtaskID]
			}
		}
	}
	slices.SortStableFunc(items, func(a, b Decision) int {
		return strings.Compare(a.WaitingFrom, b.WaitingFrom)
	})
	return items
}

func (in InputRequest) PlainQuestion() string {
	switch {
	case strings.HasPrefix(in.Summary, limitReached):
		return in.Summary
	case in.Phase == "plan":
		return "Does this plan cover what you want? You can approve it or suggest a change."
	case in.BlockedTransition == "rework_plan":
		return "A check found a problem. Does this repair sound right, or would you like to change it?"
	case in.IsCheckoutBlock():
		return "Your project has local changes or a Git operation in progress. VibeQ will check again automatically. Would you like help deciding what to do?"
	case in.Summary == "merge conflict":
		return "Two changes affect the same part of the project. Which result would you like to keep?"
	case in.Phase == "merge":
		return "Your change is ready, but delivery paused. Would you like help deciding how to finish it?"
	case in.Phase == "planning" || in.BlockedTransition == "repair_error":
		return "Your assistant couldn’t finish the plan. What should it take into account when it tries again?"
	default:
		return "Work paused before this step finished. What would you like the assistant to try next?"
	}
}

// ApproveMerge checks the displayed revision and readiness in the same
// statement as the approval. A refresh or another client can win the race.
func (s *Store) ApproveMerge(d Decision) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := claimMerge(tx, d, false); err != nil {
		return err
	}
	if err := s.recordApproval(tx, d.ParentID, d.SubtaskID, "merge", d.Candidate); err != nil {
		return err
	}
	return tx.Commit()
}

// A revision request and an approval compete for the same exact version.
// Only one may proceed, even if two clients read the decision together.
func claimMerge(tx *sql.Tx, d Decision, revise bool) error {
	if d.Kind != "merge" {
		return ErrDiscussionChanged
	}
	query := `UPDATE parents SET merge_requested=?,needs_input=?,updated_at=?
		WHERE id=? AND status='merge_pending' AND needs_input=0 AND merge_requested=0
		AND coalesce(candidate_commit,'')=? AND updated_at=?`
	args := []any{!revise, revise, Now(), d.ParentID, d.Candidate, d.WaitingFrom}
	if d.SubtaskID != "" {
		args[3] = d.SubtaskID
		args = append(args, d.ParentID)
		query = `UPDATE subtasks SET merge_requested=?,needs_input=?,updated_at=?
			WHERE id=? AND status='merge_pending' AND needs_input=0 AND held=0 AND merge_requested=0
			AND coalesce(candidate_commit,'')=? AND updated_at=? AND parent_id=?`
	}
	return oneDecision(tx.Exec(query, args...))
}
