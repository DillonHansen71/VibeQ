package store

import (
	"strings"

	"vibeq/internal/config"
)

var checkLabels = map[string]string{
	"model_review":       "Review of the change",
	"acceptance":         "Proposed change",
	"pr_review":          "Review of outside edits",
	"pr_check":           "Outside edits",
	"merge_acceptance":   "Combined local result",
	"conflict_review":    "Review of the conflict fix",
	"conflict_check":     "Conflict fix",
	"conflict_parent":    "Full request after the fix",
	"conflict_submitted": "One-time check after the fix",
	"conflict_previous":  "Earlier request after the fix",
	"pr_conflict_check":  "Pull requests after the fix",
	"github_preflight":   "Proposed GitHub merge",
	"github_check":       "Merged result on GitHub",
	"parent_check":       "Full request",
	"submitted_check":    "One-time check",
}

// Historical commands are represented by hashes. Match known defaults
// without exposing commands or guessing what a custom check covered.
var knownChecks = func() map[string]string {
	m := map[string]string{}
	for _, cmd := range [][]string{{"true"}, {"/bin/true"}, {"/usr/bin/true"}, {"sh", "-c", "true"}, {"sh", "-c", ":"}, {"sh", "-c", "exit 0"}, {"sh", "-c", config.FormattingCheck}} {
		kind := "placeholder"
		if !config.Placeholder(cmd) {
			kind = "formatting"
		}
		m[Hash(strings.Join(cmd, " "))] = kind
		m[Hash(strings.Join(cmd, "\x00"))] = kind
		if len(cmd) == 3 {
			m[Hash(cmd[2])] = kind
		}
	}
	return m
}()

func (c *CheckResult) describe(p PhaseAttempt, reviewPlaceholder bool) {
	c.Name = checkLabels[c.Phase]
	if c.Status == "missing" || c.Status == "skipped" {
		return
	}
	switch c.Phase {
	case "model_review", "pr_review", "conflict_review":
		c.Kind = "review"
		if reviewPlaceholder {
			c.Kind = "placeholder"
		}
	default:
		c.Kind = knownChecks[p.CriteriaHash]
		if c.Kind == "" {
			c.Kind = "project"
		}
	}
	c.Reused = c.Phase == "merge_acceptance" && c.Status == "passed" && strings.HasPrefix(p.Evidence, "reused acceptance evidence for ")
	switch c.Kind {
	case "formatting":
		c.Name += " · formatting only"
	case "project":
		c.Name += " · project check"
	}
	if c.Reused {
		c.Name += " · same version, reused"
	}
}

// Result is the user-facing outcome. Status remains the raw phase
// result in the API so existing integrations can still audit the run.
func (c CheckResult) Result() string {
	if c.Kind == "placeholder" && c.Status == "passed" {
		return "placeholder"
	}
	return c.Status
}

func (c CheckResult) Description() string {
	if c.Subtask != "" {
		return c.Subtask + " · " + c.Name
	}
	return c.Name
}

// CheckLimit calls out gaps in the available evidence, including guided
// projects which have only the built-in Git formatting check.
func (t Task) CheckLimit() string {
	checks := t.Checks()
	if len(checks) == 0 {
		return "No checks recorded yet."
	}
	var formatting, reviewed, verified, empty, skipped bool
	for _, c := range checks {
		switch c.Result() {
		case "placeholder":
			empty = true
		case "skipped":
			skipped = true
		case "passed":
			switch c.Kind {
			case "project":
				verified = true
			case "review":
				reviewed = true
			case "formatting":
				formatting = true
			}
		}
	}
	switch {
	case !verified && formatting:
		return "Formatting was checked. No project test is recorded as passing."
	case !verified && reviewed:
		return "A review passed. No project test is recorded as passing."
	case !verified && empty:
		return "Placeholder steps do not check the change. Try it yourself before approving."
	case !verified && skipped:
		return "Checks were skipped. Try the change before relying on it."
	case empty:
		return "Some steps use placeholders and did not check the change."
	}
	return ""
}
