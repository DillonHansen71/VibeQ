package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"vibeq/internal/config"
	"vibeq/internal/store"
	"vibeq/internal/tui"
)

func TestDiscussPausedTaskAndResumeWithAgreedGuidance(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.RetryLimit = 0
	cfg.Commands.Plan = []string{"sh", "-ec", `
request=$(cat)
case "$request" in
  *'Help the user decide'*)
    case "$request" in
      *'"message":"Yes, go ahead."'*) echo '{"message":"I will use blue.","agreed":true}' ;;
      *'"message":"Use blue please."'*)
        case "$request" in *'Why is a choice needed?'*) ;; *) exit 1 ;; esac
        echo '{"message":"Shall I apply that choice?","proposal":"Use blue for the button.","action":"retry"}' ;;
      *'"message":"Why is a choice needed?"'*) echo '{"message":"The two designs use different button colors. Which do you prefer?"}' ;;
      *'COLOR_CHOICE_UNSET'*) echo '{"message":"Which color should the button use?"}' ;;
      *) exit 1 ;;
    esac ;;
  *) echo 'Update the button and verify its color.' ;;
esac`}
	cfg.Commands.Work = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in *'Use blue for the button.'*) echo blue > color.txt ;; *) echo COLOR_CHOICE_UNSET >&2; exit 1 ;; esac`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `test "$(cat color.txt)" = blue`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Update the button")
	work(t, repo)
	open := func() tui.Model {
		m := tui.New(repo)
		press(&m, tea.KeyTab)
		press(&m, tea.KeyEnter)
		return m
	}
	m = open()
	if v := m.View(); !strings.Contains(v, "Which color should the button use?") || strings.Contains(v, "COLOR_CHOICE_UNSET") || !strings.Contains(v, "Enter reply") {
		t.Fatal(v)
	}
	st, err := store.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	original := state(t, repo).Inputs[0]
	reply := func(text string) {
		press(&m, tea.KeyEnter)
		submit(&m, text)
		work(t, repo)
		m = open()
	}
	reply("Why is a choice needed?")
	if !strings.Contains(m.View(), "two designs") || !state(t, repo).Tasks[0].NeedsInput {
		t.Fatal(m.View())
	}
	if err := st.Reply(original, "stale message"); err != store.ErrDiscussionChanged {
		t.Fatalf("stale reply: %v", err)
	}
	reply("Use blue please.")
	if !strings.Contains(m.View(), "Use blue for the button.") || !state(t, repo).Tasks[0].NeedsInput {
		t.Fatal(m.View())
	}
	reply("Yes, go ahead.")
	s := state(t, repo)
	task := s.Tasks[0]
	if task.Status != "merge_pending" || task.NeedsInput || len(s.Inputs) != 0 {
		t.Fatalf("after agreement: %+v", task.Parent)
	}
	if got := git(t, repo, "show", task.CandidateCommit+":color.txt"); got != "blue" {
		t.Fatal(got)
	}
	typeText(&m, "l")
	if !strings.Contains(m.View(), "Previous discussion") || !strings.Contains(m.View(), "Yes, go ahead.") {
		t.Fatal(m.View())
	}
}

func TestAgreeOnMergeConflictResolution(t *testing.T) {
	repo := initRepo(t)
	git(t, repo, "switch", "main")
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.Commands.Plan = []string{"sh", "-ec", `case "$(cat)" in *"Help the user decide"*) echo '{"message":"Both versions changed the heading. Keep both?","action":"resolve_conflict","proposal":"Combine both headings."}' ;; *) echo 'Edit the heading.' ;; esac`}
	cfg.Commands.Work = []string{"sh", "-ec", `echo Candidate > README.md`}
	cfg.Commands.Rework = []string{"sh", "-ec", `case "$VIBEQ_PROMPT" in *'Combine both headings.'*) echo 'Target and candidate' > README.md ;; *) exit 1 ;; esac`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `! grep '^<<<<<<<' README.md`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Update the heading")
	work(t, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("Target\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "README.md")
	git(t, repo, "commit", "-m", "Edit heading")
	m = tui.New(repo)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	typeText(&m, "m")
	work(t, repo)
	m = tui.New(repo)
	press(&m, tea.KeyTab)
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "Keep both?") {
		t.Fatal(m.View())
	}
	typeText(&m, "a")
	work(t, repo)
	if got := git(t, repo, "show", "main:README.md"); got != "Target and candidate" || state(t, repo).Tasks[0].Status != "complete" {
		t.Fatalf("merge result %q, %+v", got, state(t, repo).Inputs)
	}
}

func TestDiscussionAmendsRepairAndRevalidates(t *testing.T) {
	repo := initRepo(t)
	cfg := config.Default()
	cfg.AutoMerge = false
	cfg.RetryLimit = 0
	cfg.Commands.Plan = []string{"sh", "-ec", `
request=$(cat)
if test "$VIBEQ_PLAN_KIND" = discussion; then
	case "$request" in
		*'"message":"Make it mint."'*) echo '{"message":"May I switch the accent to mint and check it?","action":"apply_repair","proposal":"Use the mint accent and verify the result."}' ;;
		*) echo '{"message":"The accent is missing. Which color should I use?"}' ;;
	esac
else
	echo 'Inspect the theme and verify the result.'
fi`}
	cfg.Commands.Work = []string{"sh", "-ec", "echo missing > accent"}
	cfg.Commands.Rework = []string{"sh", "-ec", `case "$VIBEQ_PLAN" in *'Use the mint accent'*) echo mint > accent;; *) exit 1;; esac`}
	cfg.Commands.Acceptance = []string{"sh", "-ec", `test "$(cat accent)" = mint || { echo VALIDATION_ERROR; exit 1; }`}
	if err := config.Save(repo, cfg); err != nil {
		t.Fatal(err)
	}
	m := tui.New(repo)
	submit(&m, "Choose an accent")
	work(t, repo)
	open := func() tui.Model { m := tui.New(repo); press(&m, tea.KeyTab); press(&m, tea.KeyEnter); return m }
	m = open()
	if !strings.Contains(m.View(), "Which color should I use?") || strings.Contains(m.View(), "VALIDATION_ERROR") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEnter)
	submit(&m, "Make it mint.")
	work(t, repo)
	m = open()
	typeText(&m, "a")
	work(t, repo)
	task := state(t, repo).Tasks[0]
	if task.Status != "merge_pending" || git(t, repo, "show", task.CandidateCommit+":accent") != "mint" {
		t.Fatalf("repair result: %+v", task)
	}
	for _, phase := range task.Phases {
		if phase.Phase == "acceptance" && phase.Status == "passed" && phase.CommitID == task.CandidateCommit {
			return
		}
	}
	t.Fatal("missing validation of the agreed repair")
}

func TestNewProjectChoosePreviewAndReviseLocalConflictFix(t *testing.T) {
	for _, automatic := range []bool{true, false} {
		name := "Ask first"
		if automatic {
			name = "Suggest a fix"
		}
		t.Run(name, func(t *testing.T) {
			repo := initRepo(t)
			git(t, repo, "switch", "main")
			cfg := config.Default()
			cfg.AutoMerge = true
			cfg.Commands.Plan = []string{"sh", "-ec", `case "$(cat)" in *"Help the user decide"*) echo '{"message":"How should these options be combined?"}' ;; *) echo 'Add a daily option.' ;; esac`}
			cfg.Commands.Work = []string{"sh", "-ec", `echo daily > README.md`}
			cfg.Commands.Rework = []string{"sh", "-ec", `test "$VIBEQ_CONFLICT_FIX" = 1
case "$VIBEQ_PROMPT" in
 *"daily first"*) echo 'daily and weekly' > README.md ;;
 *) echo 'weekly and daily' > README.md ;;
esac
echo "VIBEQ_SUMMARY=Kept $(cat README.md)."
echo 'VIBEQ_TRY=Open the schedule and check both options.'`}
			cfg.Commands.Acceptance = []string{"sh", "-ec", `grep -q daily README.md`}
			if err := config.Save(repo, cfg); err != nil {
				t.Fatal(err)
			}
			m := tui.New(repo)
			want := func(terms ...string) {
				t.Helper()
				v := m.View()
				for _, term := range terms {
					if !strings.Contains(v, term) {
						t.Fatalf("missing %q\n%s", term, v)
					}
				}
			}
			if automatic {
				submit(&m, "/conflicts")
				want("Propose a fix and wait for my approval")
				press(&m, tea.KeyDown)
				press(&m, tea.KeyEnter)
				want("Propose a fix for my approval")
			}
			submit(&m, "Offer a daily option.")
			if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("weekly\n"), 0644); err != nil {
				t.Fatal(err)
			}
			git(t, repo, "commit", "-am", "Offer weekly")
			original := git(t, repo, "rev-parse", "HEAD")
			open := func() {
				t.Helper()
				work(t, repo)
				if got := git(t, repo, "rev-parse", "HEAD"); got != original {
					t.Fatalf("branch changed before approval %s", got)
				}
				m = tui.New(repo)
				submit(&m, "/inbox")
				press(&m, tea.KeyEnter)
			}
			open()
			if !automatic {
				want("How should these options be combined?", "x propose a fix")
				typeText(&m, "x")
				open()
			}
			want("Proposed conflict fix", "Kept weekly and daily.", "outside VibeQ", "README.md")
			typeText(&m, "v")
			want("Quick review", "awaiting approval", "Kept weekly and daily.", "Open the schedule")
			if strings.Contains(m.View(), "Combined local result") || len(state(t, repo).Tasks[0].Guidance()) != 0 {
				t.Fatal("presented an unapproved fix as merged", m.View())
			}
			press(&m, tea.KeyEsc)
			typeText(&m, "d")
			want("Proposed fix", "+weekly and daily", "-weekly")
			press(&m, tea.KeyTab)
			want("Original request", "+daily", "-readme")
			press(&m, tea.KeyTab)
			want("Changes already on the branch", "+weekly")
			press(&m, tea.KeyEsc)
			press(&m, tea.KeyEnter)
			submit(&m, "Put daily first.")
			open()
			want("Proposed conflict fix", "Kept daily and weekly.")
			typeText(&m, "a")
			work(t, repo)
			if got := git(t, repo, "show", "main:README.md"); got != "daily and weekly" || state(t, repo).Tasks[0].Status != "complete" {
				t.Fatalf("merge result %q, %+v", got, state(t, repo).Inputs)
			}
		})
	}
}
