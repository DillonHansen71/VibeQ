package store

import "testing"

func TestAgreementAppliesToOneChildAndTheDisplayedProposal(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.InsertParent(Parent{ID: "parent", Status: "running", Mode: "vibing", BaseCommit: "base", TargetBranch: "main", ConfigSnapshot: "{}"}); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"first", "second"} {
		if err := st.InsertSubtask(Subtask{ID: child, Key: child, ParentID: "parent", Status: "running", Prompt: child}); err != nil {
			t.Fatal(err)
		}
		if err := st.OpenSubtaskInput(child, "parent", "work", "work", "command failed", "evidence"); err != nil {
			t.Fatal(err)
		}
	}
	question := func() InputRequest {
		inputs, err := st.ListOpenInputs()
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range inputs {
			if in.SubtaskID == "first" {
				return in
			}
		}
		t.Fatal("first question missing")
		return InputRequest{}
	}
	first := Turn{Role: "assistant", Action: "retry", Proposal: "Use the small version.", Message: "Use the small version?"}
	// The assistant cannot agree on behalf of the user on its opening turn.
	if err := st.Answer(question(), first, true); err != nil {
		t.Fatal(err)
	}
	if err := st.Reply(question(), "Could you make it larger?"); err != nil {
		t.Fatal(err)
	}
	changed := Turn{Role: "assistant", Action: "retry", Proposal: "Use the large version.", Message: "Use the large version instead?"}
	if err := st.Answer(question(), changed, true); err != nil {
		t.Fatal(err)
	}
	// Even an erroneous agreement flag cannot accept a changed proposal.
	in := question()
	if in.LastTurn().Proposal != changed.Proposal {
		t.Fatalf("unexpected turn: %+v", in.LastTurn())
	}
	if err := st.AcceptDecision(in); err != nil {
		t.Fatal(err)
	}
	if err := st.AcceptDecision(in); err != ErrDiscussionChanged {
		t.Fatalf("replay: %v", err)
	}
	open, err := st.ListOpenInputs()
	if err != nil || len(open) != 1 || open[0].SubtaskID != "second" || len(open[0].Discussion) != 0 {
		t.Fatalf("sibling affected: %+v %v", open, err)
	}
	p, err := st.GetParent("parent")
	if err != nil || !p.NeedsInput {
		t.Fatalf("parent lost outstanding question: %+v %v", p, err)
	}
	guidance, err := st.RetryGuidance("parent", "first")
	if err != nil || guidance != "\nAgreed next step: Use the large version." {
		t.Fatalf("wrong guidance: %q %v", guidance, err)
	}
}
