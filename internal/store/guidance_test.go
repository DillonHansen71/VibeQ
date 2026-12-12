package store

import (
	"strings"
	"testing"
	"unicode/utf8"

	"vibeq/internal/config"
)

func TestGuidanceFollowsTheSelectedVersion(t *testing.T) {
	task := Task{Parent: Parent{CandidateCommit: "cleaned"}, Phases: []PhaseAttempt{
		{Phase: "work", Status: "passed", CommitID: "private", Evidence: "some tool output\nVIBEQ_SUMMARY=Added weekly email.\nVIBEQ_TRY=Choose weekly.\nVIBEQ_NOTE=Look on a phone."},
		{Phase: "pr_revision", Status: "passed", CommitID: "draft", Evidence: "VIBEQ_SUMMARY=Added monthly email.\nVIBEQ_TRY=Choose monthly."},
		{Phase: "pr_revision", Status: "failed", CommitID: "later", Evidence: "VIBEQ_SUMMARY=Unusable."},
		{Phase: "conflict_fix", Status: "passed", CommitID: "fix", Evidence: "VIBEQ_SUMMARY=Kept both choices.\nVIBEQ_TRY=Check both."},
		{Phase: "pr_check", Status: "passed", CommitID: "outside", Evidence: "VIBEQ_TRY=UNTRUSTED_CHECK_OUTPUT"},
	}}
	if g := task.Guidance(); len(g) != 1 || g[0].Try != "Choose weekly." || !strings.Contains(g[0].Note, "phone") {
		t.Fatal(g)
	}
	if g := task.FixGuidance("", "fix"); len(g) != 1 || g[0].Try != "Check both." {
		t.Fatal(g)
	}
	if g := task.FixGuidance("", "outside"); len(g) != 0 {
		t.Fatal(g)
	}
	task.CandidateCommit = "draft"
	if g := task.Guidance(); len(g) != 1 || g[0].Try != "Choose monthly." || g[0].Note != "" {
		t.Fatal(g)
	}
	task.CandidateCommit = "outside"
	if len(task.Guidance()) != 0 || !strings.Contains(task.Outcomes()[0], "outside VibeQ") {
		t.Fatal(task.Outcomes(), task.Guidance())
	}
	task.LandingCommit = "fix"
	if g := task.Guidance(); len(g) != 1 || g[0].Try != "Check both." {
		t.Fatal(g)
	}
}

func TestReportHidesControlsAndBoundsMessages(t *testing.T) {
	r := parseResult("unrelated\nVIBEQ_SUMMARY=Old\nVIBEQ_SUMMARY=Saved.\r\nVIBEQ_TRY=Open\tSettings.\u001b\u202e\nVIBEQ_NOTE=" + strings.Repeat("春", 600))
	if r.summary != "Saved." || r.Try != "Open Settings." || utf8.RuneCountInString(r.Note) != 420 || !strings.HasSuffix(r.Note, "…") {
		t.Fatal(r)
	}
}

func TestQuickReviewIdentifiesFormattingAndReusedEvidence(t *testing.T) {
	task := Task{Parent: Parent{ConfigSnapshot: `{"commands":{"review":["true"]}}`, CandidateCommit: "x", LandingCommit: "x"}, Phases: []PhaseAttempt{
		{Phase: "model_review", Status: "passed", CommitID: "x"},
		{Phase: "acceptance", Status: "passed", CommitID: "x", CriteriaHash: Hash("sh -c " + config.FormattingCheck)},
		{Phase: "merge_acceptance", Status: "passed", CommitID: "x", CriteriaHash: Hash("sh -c " + config.FormattingCheck), Evidence: "reused acceptance evidence for x"},
		{Phase: "github_preflight", Status: "passed", CommitID: "tip", CriteriaHash: Hash("sh\x00-c\x00" + config.FormattingCheck)},
	}}
	if s := task.CheckSummary(); s != "Checks · 1 placeholder · 3 passed" {
		t.Fatal(s, task.Checks())
	}
	cs := task.Checks()
	if cs[0].Status != "passed" || cs[0].Result() != "placeholder" || cs[1].Kind != "formatting" || !cs[2].Reused || cs[3].Kind != "formatting" || !strings.Contains(task.CheckLimit(), "No project test") {
		t.Fatal(cs, task.CheckLimit())
	}
	task.Phases[1].Status = "failed"
	task.Phases[2].Status = "skipped"
	task.Phases = task.Phases[:3]
	if !strings.Contains(task.CheckSummary(), "1 failed · 1 skipped") {
		t.Fatal(task.Checks())
	}
}
