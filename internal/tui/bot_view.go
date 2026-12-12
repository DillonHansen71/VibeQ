package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/bot"
	"vibeq/internal/config"
)

func (s *botEditor) view(repo string, width, height int) string {
	w, h := max(1, width), max(1, height)
	title := "Connect a bot"
	if s.page != botChoose {
		title = bot.ProfileName(s.p.Kind)
	}
	var lines []string
	cursor := -1
	raw := func(text string) {
		lines = append(lines, strings.Split(ansi.Hardwrap(outputText(text), w, true), "\n")...)
	}
	note := func(text string) {
		for _, line := range strings.Split(ansi.Wordwrap(outputText(text), w, ""), "\n") {
			raw(line)
		}
	}
	label := func(text string) { lines = append(lines, titleStyle.Render(trunc(text, w))) }
	choose := func(msg string, selected bool) {
		if selected {
			cursor = len(lines)
			lines = append(lines, selStyle.Render(fit("> "+msg, w)))
		} else {
			lines = append(lines, trunc("  "+msg, w))
		}
	}
	hint := "↑↓ choose · Enter open · Esc back"
	p := s.p
	switch s.page {
	case botChoose:
		note("Each bot sees its own requests.")
		lines = append(lines, "")
		for i, kind := range botKinds {
			saved, err := bot.ReadProfile(repo, kind)
			state := "Off"
			if err != nil {
				state = "Check settings"
			} else if saved.Enabled {
				state = "On · " + saved.Branch
			}
			choose(bot.ProfileName(kind)+" · "+state, s.index == i)
			description := map[string]string{bot.GrokBuild: "Use the Grok Build CLI here.", bot.GrokBot: "Cloud · Bring an HTTPS gateway.", bot.Local: "Use a local MCP client."}[kind]
			lines = append(lines, mutedStyle.Render(trunc("    "+description, w)), "")
		}
		note("Only connect assistants you trust.")
	case botSettings:
		enabled := "Off"
		if p.Enabled {
			enabled = "On"
		}
		label(enabled + " · Read its own requests and results")
		options := s.options()
		for i, o := range options {
			choose(o.label, s.cursor == i)
		}
		hint = "↑↓ select · Space change · s review · Esc cancel"
		if p.Enabled {
			hint = "i details · " + hint
		}
		if h >= 13 {
			lines = append(lines, "")
			note(options[s.cursor].description)
		}
	case botReview:
		if s.disable {
			label("Turn off " + title + "?")
			note("New calls will stop. The project keeps existing tasks and their history.")
			if p.Kind == bot.GrokBot {
				note("The current key will stop working.")
			}
			if p.Kind == bot.GrokBuild {
				note("You can remove the Grok Build entry on the next screen.")
			}
		} else if s.rotate {
			label("Replace the connection key?")
			note("The current key will stop working. Copy the replacement into the Grok Bot connector to keep using it.")
		} else {
			if p.Enabled {
				label("Review access before saving")
			} else {
				label("Review access before enabling")
			}
			dest := "Local branch · " + p.Branch
			if s.project != "" {
				dest = "GitHub · " + s.project + " → " + p.Branch
			}
			note(dest)
			if p.Kind == bot.GrokBot {
				note("Each conversation sees its own tasks. The worker listens on " + p.Address() + " only. You provide the HTTPS gateway.")
			} else {
				note("This connection sees tasks it submitted from this project.")
			}
			if slices.Contains(p.Allow, "submit") {
				if p.Mode == config.Vibes {
					note("Work waits for plan approval.")
				} else {
					note("Submitted requests can start work immediately.")
				}
				note("Project assistants can read and edit files on this computer.")
			}
			if len(p.Allow) == 0 {
				label("Read only")
				note("Can check its requests and results. Cannot start work, reply or approve changes.")
			} else {
				label("Additional access")
				for _, o := range s.options() {
					if slices.Contains(p.Allow, o.key) {
						note("  • " + strings.TrimPrefix(o.label, "[✓] "))
					}
				}
			}
			if !slices.Contains(p.Allow, "merge") && !slices.Contains(p.Allow, "publish") {
				note("You keep delivery approval.")
			}
		}
		hint = "Enter confirm · Esc cancel · ↑↓ scroll"
	case botDetails:
		hint = "Esc back · ↑↓ scroll"
		if !p.Enabled {
			label("Connection off")
			note("Existing requests remain in your project.")
			if p.Kind == bot.GrokBuild {
				hint = "r remove Grok Build entry · Esc back"
			}
			break
		}
		label("Enabled · " + p.Branch)
		switch p.Kind {
		case bot.GrokBot:
			if s.token != "" {
				if s.reveal {
					note("Private key · Copy now. Closing this screen hides it permanently.")
					raw(s.token)
				} else {
					label("k · Reveal your new private key")
				}
				hint = "k show or hide key · Esc back · ↑↓ scroll"
			}
			note(s.status)
			note("1. Point your HTTPS gateway to the private address below.")
			raw("http://" + p.Address() + "/mcp")
			note("2. In Grok Bot, add the gateway’s HTTPS address as a Streamable HTTP connector.")
			note("3. Set its Authorization header to Bearer followed by a space and your private key. Never paste the key in chat.")
			if s.token == "" {
				note("Lost the key? Go back and select Replace access key.")
			}
		case bot.GrokBuild:
			if s.verified {
				label("✓ Tools match your saved permissions")
				hint = "v verify again · r remove entry · Esc back"
			} else {
				note("Press g to register VibeQ in this project. Then reopen the project in Grok Build and review its trust settings.")
				note("Press v to verify that Grok Build can see the tools.")
				hint = "g register · v verify · r remove entry · Esc back"
			}
		case bot.Local:
			note("In your assistant’s MCP settings select local command or stdio.")
			label("Command")
			raw("vibeq")
			label("Arguments · one per line")
			raw("--repo\n" + repo + "\nmcp\n--profile\nlocal")
			note("Reconnect after changing access.")
		}
		if slices.Contains(p.Allow, "submit") {
			note("Try asking “Use VibeQ to save a request for later to improve the settings page.”")
			if s.verified {
				note("For a list, try “Preview two VibeQ requests. Add weekly emails and update the guide. Show me who would work on each before you start.”")
			}
		} else {
			note("Try asking “Which of your VibeQ requests need my input?”")
		}
	case botRegistration:
		hint = "Enter confirm · Esc back"
		if s.action == bot.Install || s.action == bot.InstallLocal {
			label("Register in Grok Build?")
			if s.newSettings {
				hint = "Space change · Enter confirm · Esc back"
				if s.action == bot.InstallLocal {
					label("Keep on this computer")
					note("VibeQ will keep the new .grok/config.toml out of shared changes with a local Git exclude rule. The rule also applies to future settings in this file.")
				} else {
					label("Use project sharing settings")
					note("The new .grok/config.toml follows your project's usual sharing rules. Unsaved local changes can pause merges.")
				}
			} else {
				note("Your existing .grok/config.toml keeps its current sharing settings. If this file is shared, review and save the update before merging other changes.")
			}
			note("Grok Build will add a project connection named vibeq. Each person needs to enable their own connection.")
		} else {
			label("Remove the Grok Build entry?")
			note("Grok Build will remove the VibeQ entry from .grok/config.toml. Project tasks, other entries and local sharing rules stay in place.")
		}
	}
	heading := masthead(title, w, false, 0)
	if h == 1 {
		return trunc(heading, w)
	}
	if ansi.StringWidth(hint) > w {
		switch s.page {
		case botChoose:
			hint = "↑↓ · Enter open · Esc"
		case botSettings:
			hint = "Space change · s review · Esc"
			if w < 30 {
				hint = "Space · s save · Esc"
			}
		case botReview, botRegistration:
			hint = "Enter confirm · Esc"
			if s.page == botRegistration && s.newSettings {
				hint = "Space · Enter · Esc"
			}
		case botDetails:
			hint = "↑↓ scroll · Esc"
			if s.token != "" {
				hint = "k key · ↑↓ · Esc"
			}
			if p.Kind == bot.GrokBuild && p.Enabled {
				hint = "g add · v test · r remove · Esc"
			}
			if p.Kind == bot.GrokBuild && !p.Enabled {
				hint = "r remove · Esc"
			}
		}
	}
	footer := []string{mutedStyle.Render(shortcutHint(hint, w))}
	if s.message != "" && h >= 4 {
		msg := strings.Split(ansi.Hardwrap(ansi.Wordwrap(oneLine(outputText(s.message)), w, ""), w, true), "\n")
		var notice []string
		for _, line := range msg[:min(len(msg), max(1, h/3))] {
			notice = append(notice, warnStyle.Render(line))
		}
		footer = append(notice, footer...)
	}
	available := max(0, h-1-len(footer))
	start := min(s.scroll, max(0, len(lines)-available))
	if cursor >= 0 {
		start = min(max(0, cursor-available/2), max(0, len(lines)-available))
	}
	if cursor < 0 {
		s.scroll = start
	}
	if len(lines) > available && w >= 46 {
		heading = trunc(heading+mutedStyle.Render(fmt.Sprintf(" · %d–%d of %d", start+1, start+available, len(lines))), w)
	}
	out := []string{heading}
	out = append(out, lines[start:min(len(lines), start+available)]...)
	for len(out) < h-len(footer) {
		out = append(out, "")
	}
	return strings.Join(append(out, footer...), "\n")
}
