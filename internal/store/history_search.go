package store

import (
	"fmt"
	"strings"
	"time"
)

type SearchArea string

const (
	Everywhere     SearchArea = "All"
	FileSearch     SearchArea = "Files"
	DecisionSearch SearchArea = "Decisions"
	PeopleSearch   SearchArea = "People"
	CheckSearch    SearchArea = "Checks"
	BranchSearch   SearchArea = "Branches"
	DateSearch     SearchArea = "Dates"
	ReviewSearch   SearchArea = "Pull requests"
)

var SearchAreas = []SearchArea{Everywhere, FileSearch, DecisionSearch, PeopleSearch, CheckSearch, BranchSearch, DateSearch, ReviewSearch}

type HistoryFilter struct {
	Area                                                   SearchArea
	Text, File, Requester, Assignee, Branch, Since, Before string
}

func (f HistoryFilter) Validate() error {
	if f.Area != "" {
		valid := false
		for _, name := range SearchAreas {
			if name == f.Area {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("unknown history category")
		}
	}
	for _, date := range []string{f.Since, f.Before} {
		if date != "" {
			if _, err := time.Parse(time.DateOnly, date); err != nil {
				return fmt.Errorf("use a date like 2026-12-01")
			}
		}
	}
	if f.Before != "" && f.Since >= f.Before {
		return fmt.Errorf("choose an end date later than the start date")
	}
	return nil
}

func matchesText(line, query string) bool {
	return query == "" || strings.Contains(strings.ToLower(line), query)
}

func (f HistoryFilter) Match(e HistoryEntry) (string, bool) {
	date, _, _ := strings.Cut(e.UpdatedAt, "T")
	if date < f.Since || f.Before != "" && date >= f.Before ||
		!matchesText(e.Requester, strings.ToLower(f.Requester)) || !matchesText(e.Assignee, strings.ToLower(f.Assignee)) || !matchesText(e.Branch, strings.ToLower(f.Branch)) {
		return "", false
	}
	var file string
	if f.File != "" {
		var ok bool
		file, ok = e.MatchIn(FileSearch, f.File)
		if !ok {
			return "", false
		}
	}
	line, ok := e.MatchIn(f.Area, f.Text)
	if file != "" && strings.TrimSpace(f.Text) == "" {
		line = file
	}
	return line, ok
}

func (e HistoryEntry) Match(query string) (string, bool) { return e.MatchIn(Everywhere, query) }

// MatchIn returns a matching, user-facing line so the reader can see
// why the request was found. A blank category lists records of that type.
func (e HistoryEntry) MatchIn(area SearchArea, query string) (string, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if area == "" {
		area = Everywhere
	}
	all := area == Everywhere
	if all && q != "" && e.Batch != nil && matchesText("Batch "+e.Batch.ID, q) {
		return fmt.Sprintf("Batch %s · %d of %d", e.Batch.ID, e.Batch.Position, e.Batch.Size), true
	}
	if all || area == ReviewSearch {
		for _, pr := range e.Reviews {
			line := "PR · " + pr.SearchText()
			if matchesText(line, q) {
				return line, true
			}
		}
	}
	if all {
		for _, line := range e.Outcomes {
			if matchesText(line, q) {
				return line, true
			}
		}
	}
	if all && q != "" {
		for _, g := range e.Guidance {
			if matchesText(g.Try, q) {
				return g.Label() + "Try it · " + g.Try, true
			}
			if matchesText(g.Note, q) {
				return g.Label() + "Note · " + g.Note, true
			}
		}
	}
	if all || area == DecisionSearch {
		for _, line := range e.Discussion {
			if matchesText(line, q) {
				return line, true
			}
		}
		for _, approval := range e.Approvals {
			label := strings.ReplaceAll(approval.Action, "_", " ")
			line := fmt.Sprintf("Approved · %s · %s · #%d", label, approval.By, approval.Sequence)
			if matchesText(line, q) {
				return line, true
			}
		}
	}
	if all && q != "" {
		for _, link := range e.Related {
			line := link.Label() + " · " + link.ID + " · " + link.Title
			if matchesText(line, q) {
				return line, true
			}
		}
		for line := range strings.SplitSeq(e.Details, "\n") {
			if matchesText(line, q) {
				return strings.TrimSpace(line), true
			}
		}
	}
	if area == FileSearch || all && q != "" {
		for _, file := range e.Files {
			if matchesText(file, q) {
				return "File · " + file, true
			}
		}
	}
	if area == CheckSearch || all && q != "" {
		for _, check := range e.Checks {
			label := strings.ReplaceAll(check.Phase, "_", " ")
			if check.Name != "" && !matchesText(label, q) {
				label = check.Name
			}
			line := label + " · " + check.Result()
			if check.Subtask != "" {
				line = check.Subtask + " · " + line
			}
			if matchesText(line, q) {
				return line, true
			}
		}
	}
	if area == PeopleSearch {
		for _, field := range []string{e.Requester, e.Assignee} {
			if field != "" && matchesText(field, q) {
				return "", true
			}
		}
		for _, approval := range e.Approvals {
			if matchesText(approval.By, q) {
				return "Approved by " + approval.By, true
			}
		}
	}
	if area == BranchSearch {
		return "", matchesText(e.Branch, q)
	}
	if area == DateSearch {
		return "", matchesText(e.UpdatedAt, q)
	}
	if all {
		for _, field := range []string{e.Title, e.ID, e.Branch, e.Requester, e.Assignee, e.Progress, e.UpdatedAt} {
			if matchesText(field, q) {
				if len(e.Outcomes) > 0 {
					return e.Outcomes[0], true
				}
				return "", true
			}
		}
	}
	return "", false
}
