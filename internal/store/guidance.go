package store

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Guidance is optional, human-readable advice from the assistant. An
// assistant's notes never count as check evidence or executable actions.
type Guidance struct {
	Part string `json:"part,omitempty"`
	Try  string `json:"try,omitempty"`
	Note string `json:"note,omitempty"`
}

func (g Guidance) Label() string {
	if g.Part == "" {
		return ""
	}
	return g.Part + " · "
}

type resultNote struct {
	Guidance
	summary string
}

func reportText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 420 {
		s = string([]rune(s)[:419]) + "…"
	}
	return s
}

func parseResult(output string) resultNote {
	var r resultNote
	// Some harnesses echo earlier messages and repeat their final response.
	// Take the last non-empty value for each explicitly named line.
	for line := range strings.SplitSeq(output, "\n") {
		name, val, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		var field *string
		switch name {
		case "VIBEQ_SUMMARY":
			field = &r.summary
		case "VIBEQ_TRY":
			field = &r.Try
		case "VIBEQ_NOTE":
			field = &r.Note
		default:
			continue
		}
		if value := reportText(val); value != "" {
			*field = value
		}
	}
	return r
}

// A public commit can have a different ID from the original private
// work, as can a clean local merge. Give exact matches priority over
// that original, and never present a discarded draft as the result.
func selectedResult(phases []PhaseAttempt, selected string) resultNote {
	var original *PhaseAttempt
	for i := len(phases) - 1; i >= 0; i-- {
		p := &phases[i]
		if p.Status != "passed" {
			continue
		}
		match := selected != "" && p.CommitID == selected
		switch p.Phase {
		case "pr_check":
			if match {
				return resultNote{summary: "Included changes made outside VibeQ. Review the current edits."}
			}
		case "pr_revision", "conflict_fix":
			if !match {
				continue
			}
			r := parseResult(p.Evidence)
			if p.Phase == "pr_revision" {
				r.summary = cmp.Or(r.summary, "Revised the pull request.")
			} else {
				r.summary = cmp.Or(r.summary, "Merged the approved conflict fix.")
			}
			return r
		case "work", "rework", "local_revision":
			if match {
				return parseResult(p.Evidence)
			}
			if original == nil {
				original = p
			}
		}
	}
	if original != nil {
		return parseResult(original.Evidence)
	}
	return resultNote{}
}

func WorkSummary(phases []PhaseAttempt, selected string) string {
	return selectedResult(phases, selected).summary
}

func (t Task) resultNotes() (outcomes []string, guidance []Guidance) {
	add := func(part string, phases []PhaseAttempt, landing, candidate string) {
		r := selectedResult(phases, cmp.Or(landing, candidate))
		r.Part = part
		if r.summary != "" {
			outcomes = append(outcomes, r.Label()+r.summary)
		}
		if r.Try != "" || r.Note != "" {
			guidance = append(guidance, r.Guidance)
		}
	}
	if len(t.Subtasks) == 0 {
		add("", t.Phases, t.LandingCommit, t.CandidateCommit)
	}
	for _, sub := range t.Subtasks {
		add(sub.Key, sub.Phases, sub.LandingCommit, sub.CandidateCommit)
	}
	return
}

func (t Task) Outcomes() []string {
	outcomes, _ := t.resultNotes()
	return outcomes
}

func (t Task) Guidance() []Guidance {
	_, guidance := t.resultNotes()
	return guidance
}

// FixGuidance reads only the proposal shown in the decision. Its
// instructions must stay separate from the approved request outcome.
func (t Task) FixGuidance(child, revision string) []Guidance {
	phases := t.Phases
	if child != "" {
		phases = nil
		for _, sub := range t.Subtasks {
			if sub.ID == child {
				phases = sub.Phases
				break
			}
		}
	}
	for i := len(phases) - 1; i >= 0; i-- {
		p := phases[i]
		if p.Phase == "conflict_fix" && p.Status == "passed" && p.CommitID == revision && revision != "" {
			return []Guidance{parseResult(p.Evidence).Guidance}
		}
	}
	return nil
}
