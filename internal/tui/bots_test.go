package tui_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/bot"
	"vibeq/internal/tui"
)

func TestFirstGrokBotConnectionReviewRotateAndDisable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := initRepo(t)
	m := tui.New(repo)
	view := func(want ...string) {
		t.Helper()
		v := ansi.Strip(m.View())
		for _, term := range want {
			if !strings.Contains(v, term) {
				t.Fatalf("missing %q on the connection screen", term)
			}
		}
	}
	profile := func() bot.Profile {
		t.Helper()
		p, err := bot.ReadProfile(repo, bot.GrokBot)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	submit(&m, "/bots")
	view("Connect a bot", "Grok Bot · Off", "HTTPS gateway", "Grok Build", "Local assistant")
	press(&m, tea.KeyEnter)
	view("Review the plan first", "[✓] Delegate requests", "[✓] Discuss questions", "[ ] Read patches", "[ ] Approve local merges")
	typeText(&m, "s")
	view("Review access", "Local branch · main", "127.0.0.1", "You keep delivery approval")
	press(&m, tea.KeyEsc)
	if profile().Enabled {
		t.Fatal("enabled on cancel")
	}
	press(&m, tea.KeyDown)
	press(&m, tea.KeySpace)
	typeText(&m, "s")
	view("Submitted requests can start work immediately")
	press(&m, tea.KeyEnter)
	view("Enabled · main", "k · Reveal", "Authorization")
	p := profile()
	if !p.Enabled || p.Mode != "vibing" || p.Digest == "" || !slices.Equal(p.Allow, []string{"reply", "submit"}) {
		t.Fatal("saved the wrong settings")
	}
	secretPattern := regexp.MustCompile(`[a-zA-Z0-9_-]{43}`)
	if secretPattern.MatchString(m.View()) {
		t.Fatal("key appeared without reveal")
	}
	typeText(&m, "k")
	secret := secretPattern.FindString(m.View())
	digest := sha256.Sum256([]byte(secret))
	if secret == "" || hex.EncodeToString(digest[:]) != p.Digest {
		t.Fatal("revealed key does not match the connection")
	}
	for _, width := range []int{22, 32, 43, 50, 75, 88} {
		send(&m, tea.WindowSizeMsg{Width: width, Height: 19})
		v := m.View()
		if !strings.Contains(strings.ReplaceAll(ansi.Strip(v), "\n", ""), secret) {
			t.Fatalf("key cut off at %d columns", width)
		}
		lines := strings.Split(v, "\n")
		if len(lines) > 19 {
			t.Fatal("too many rows")
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Fatalf("too wide at %d columns", width)
			}
		}
	}
	press(&m, tea.KeyEsc)
	typeText(&m, "i")
	typeText(&m, "k")
	view("Lost the key?")
	if strings.Contains(m.View(), secret) {
		t.Fatal("recovered a plaintext secret from settings")
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyUp)
	press(&m, tea.KeyEnter)
	view("Replace the connection key?")
	press(&m, tea.KeyEnter)
	if q := profile(); q.Digest == p.Digest || q.Identity != p.Identity {
		t.Fatal("wrong rotation result")
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	view("Turn off Grok Bot?")
	press(&m, tea.KeyEnter)
	view("Connection off")
	if d := profile(); d.Enabled || d.Digest != "" {
		t.Fatal("did not revoke")
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	press(&m, tea.KeyEsc)
	if strings.Contains(m.View(), secret) {
		t.Fatal("key leaked onto main screen")
	}
}

func TestGrokBuildRegistrationRequiresSeparateConfirmation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := initRepo(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "actions")
	t.Setenv("TEST_ACTIONS", log)
	for name, script := range map[string]string{
		"grok": `#!/bin/sh
case "$*" in
 "mcp list --json")
   if test -f .grok/config.toml; then
      echo '[{"name":"vibeq","scope":"project","command":"vibeq","args":["mcp","--profile","grok-build"]}]'
   else echo '[]'; fi ;;
 "mcp list-tools vibeq") echo 'vibeq_project vibeq_list vibeq_task vibeq_events vibeq_submit vibeq_start vibeq_submit_batch vibeq_start_batch vibeq_reply vibeq_propose_fix';;
 *) mkdir -p .grok; echo 'entry' >.grok/config.toml; echo "$*" >> "$TEST_ACTIONS";;
esac`,
		"vibeq": "#!/bin/sh\nexit 0",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := tui.New(repo)
	submit(&m, "/bots")
	press(&m, tea.KeyDown)
	press(&m, tea.KeyEnter)
	typeText(&m, "s")
	press(&m, tea.KeyEnter)
	typeText(&m, "g")
	if !strings.Contains(m.View(), ".grok/config.toml") || !strings.Contains(m.View(), "Keep on this computer") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeySpace)
	if !strings.Contains(m.View(), "Use project sharing settings") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("wrote client settings without confirmation")
	}
	typeText(&m, "g")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	if cmd == nil {
		t.Fatal("expected registration")
	}
	send(&m, cmd())
	if !strings.Contains(m.View(), "Registered.") {
		t.Fatal(m.View())
	}
	if got := git(t, repo, "status", "--porcelain", "--", ".grok/"); got != "" {
		t.Fatal("registration blocked delivery", got)
	}
	b, err := os.ReadFile(log)
	if err != nil || string(b) != "mcp add --scope project vibeq -- vibeq mcp --profile grok-build\n" {
		t.Fatalf("client command %q error %v", b, err)
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")})
	m = next.(tui.Model)
	if cmd == nil {
		t.Fatal("expected verification")
	}
	send(&m, cmd())
	shows(t, &m, "Tools match your saved permissions", "Preview two VibeQ requests", "v verify again")
	if strings.Contains(m.View(), "Press g to register") {
		t.Fatal(m.View())
	}
}

func TestBotSetupOtherClientUsesLocalCommandAndSafePermissions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := initRepo(t)
	m := tui.New(repo)
	submit(&m, "/bots")
	press(&m, tea.KeyEnd)
	press(&m, tea.KeyEnter)
	for range 7 {
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeySpace)
	typeText(&m, "s")
	if !strings.Contains(m.View(), "Approve local merges") || strings.Contains(m.View(), "keep delivery approval") {
		t.Fatal(m.View())
	}
	press(&m, tea.KeyEsc)
	press(&m, tea.KeySpace)
	typeText(&m, "s")
	press(&m, tea.KeyEnter)
	if !strings.Contains(m.View(), "--profile\nlocal") || !strings.Contains(m.View(), "--repo") {
		t.Fatal(m.View())
	}
	p, err := bot.ReadProfile(repo, bot.Local)
	if err != nil || !p.Enabled || p.Digest != "" || slices.Contains(p.Allow, "merge") {
		t.Fatal(err, p)
	}
	press(&m, tea.KeyEsc)
	for range 3 {
		press(&m, tea.KeyDown)
	}
	press(&m, tea.KeySpace)
	press(&m, tea.KeyDown)
	press(&m, tea.KeySpace)
	typeText(&m, "s")
	shows(t, &m, "Review access before saving", "Read only", "Cannot start work")
	press(&m, tea.KeyEnter)
	shows(t, &m, "Which of your VibeQ requests need my input?")
	p, err = bot.ReadProfile(repo, bot.Local)
	if err != nil || !p.Enabled || len(p.Allow) != 0 {
		t.Fatal(err, p)
	}
}
