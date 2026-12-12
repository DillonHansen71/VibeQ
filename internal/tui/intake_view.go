package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"vibeq/internal/config"
	"vibeq/internal/engine"
)

func counted(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func displayedRole(role string) string {
	name, harness, _ := strings.Cut(role, " · ")
	switch name {
	case "general", "default":
		name = "General work"
	case "frontend":
		name = "Design and frontend"
	}
	if harness != "" {
		name += " · " + assistantName(harness)
	}
	return oneLine(outputText(name))
}

func (e *batchEditor) selectedInfo(i int) engine.PlannedItem {
	item := e.review.Items[i]
	item.Overlap = nil
	for _, other := range e.review.Items[i].Overlap {
		if !e.cards[other-1].omit {
			item.Overlap = append(item.Overlap, other)
		}
	}
	return item
}

func cardNumbers(positions []int) string {
	var ids []string
	for _, n := range positions {
		ids = append(ids, "#"+strconv.Itoa(n))
	}
	return strings.Join(ids, ", ")
}

func (e *batchEditor) planning() string {
	if e.settings.Mode == config.Vibes {
		return "Review plans first"
	}
	return "Start after planning"
}

func (e *batchEditor) timing() string {
	if e.settings.Backlog {
		return "Save for later"
	}
	return "Queue now"
}

func (e *batchEditor) view(w, h int) string {
	w = max(1, w)
	switch e.page {
	case writeList, editGoal, editCard:
		return e.textView(w, h)
	case assignCard:
		return e.rolesView(w, h)
	case confirmList, listHelp:
		return e.confirmView(w, h)
	}
	return e.cardsView(w, h)
}

func (e *batchEditor) textView(w, h int) string {
	title, description, hint := "New batch", "Paste a list or type one request per line.", "Enter new line · Tab keep together · Ctrl+S review · Esc close"
	sub := "Bullets and numbered lists work too. Nothing starts until you confirm."
	if e.asOne {
		description = "Keep this text on one card."
		hint = "Enter new line · Tab split list · Ctrl+S review · Esc close"
	}
	if len(e.cards) > 0 {
		sub = "Keep the original list unchanged to retain your card edits."
	}
	if e.page == editCard || e.page == editGoal {
		title = fmt.Sprintf("Card %d · Edit request", e.cursor+1)
		description = "What would you like this assistant to change?"
		if e.page == editGoal {
			title = fmt.Sprintf("Card %d · Success", e.cursor+1)
			description = "How will you tell this works?"
		}
		sub = taskName(e.cards[e.cursor].item.Description)
		hint = "Ctrl+S save edit · Esc cancel"
	}
	if w < 59 {
		hint = "Ctrl+S review · Esc back"
		if e.page != writeList {
			hint = "Ctrl+S save · Esc cancel"
		}
	}
	top := []string{
		masthead(title+" · "+oneLine(outputText(e.settings.Branch)), w, false, 0),
		titleStyle.Render(description), mutedStyle.Render(sub),
		ruleStyle.Render(strings.Repeat("─", w)),
	}
	status := warnStyle.Render(oneLine(outputText(e.message)))
	if e.message == "" && e.page == writeList {
		n := len(engine.SplitRequests(e.input.Value()))
		if e.asOne && n != 0 {
			n = 1
		}
		status = mutedStyle.Render(fmt.Sprintf("%d of %d requests · %s", n, engine.MaxBatchSize, e.planning()))
	}
	bottom := []string{ruleStyle.Render(strings.Repeat("─", w)), status, mutedStyle.Render(hint)}
	return panel(w, h, top, bottom, func(limit int) []string {
		return strings.Split(e.input.View(), "\n")
	})
}

func warningFor(item engine.PlannedItem) string {
	if item.Existing != "" {
		return "Already open · " + item.Existing
	}
	if item.Duplicate > 0 {
		return fmt.Sprintf("Repeats card #%d", item.Duplicate)
	}
	if len(item.Overlap) > 0 {
		return "Possible overlap with " + cardNumbers(item.Overlap)
	}
	return ""
}

func (e *batchEditor) earlier(id string) string {
	if title := e.titles[id]; title != "" {
		return title + " · " + id
	}
	return oneLine(outputText(id))
}

func (e *batchEditor) waitHint(item engine.PlannedItem) string {
	if len(item.AfterTasks) > 0 {
		return "w · Wait for " + counted(len(item.AfterTasks), "request") + " · " + e.earlier(item.AfterTasks[0])
	}
	if len(item.Similar) > 0 {
		return "w · Similar request · " + e.earlier(item.Similar[0])
	}
	return ""
}

func (e *batchEditor) cardsView(w, h int) string {
	selected := e.selectedInfo(e.cursor)
	count := e.count()
	top := []string{
		masthead(fmt.Sprintf("Review batch · %d of %d selected", count, len(e.cards)), w, false, 0),
		titleStyle.Render(e.timing()+" · "+e.order.label()) + mutedStyle.Render(" · "+e.planning()),
		mutedStyle.Render(oneLine(outputText(e.review.Branch)) + " · " + e.review.Merge),
	}
	hint := "↑↓ choose · Space include · o order · s save later · Enter review · ? keys"
	help := "a role · e edit · g goal · w wait · x combine · J/K move · u undo · m plan"
	if w < 70 {
		hint = "Space include · o order · Enter review · ? keys"
		help = "a role · e edit · g goal · s later · Esc"
	}
	if w < 44 {
		hint = "Enter review · ? keys · Esc"
		help = "Space select · a role · o order"
	}
	if e.message != "" {
		help = warnStyle.Render(oneLine(outputText(e.message)))
	} else {
		help = mutedStyle.Render(help)
	}
	bottom := []string{ruleStyle.Render(strings.Repeat("─", w)), help, mutedStyle.Render(hint)}
	return panel(w, h, top, bottom, func(limit int) []string {
		details := []string{
			ruleStyle.Render(strings.Repeat("─", w)),
			pendStyle.Render("Assistant  ") + displayedRole(selected.By),
			mutedStyle.Render("           " + selected.Reason),
			mutedStyle.Render("Checks     " + e.review.Checks),
		}
		if note := warningFor(selected); note != "" {
			details = append(details, warnStyle.Render("Heads up   "+note))
		}
		if hint := e.waitHint(selected); hint != "" {
			details = append(details, pendStyle.Render(hint))
		}
		if selected.Success != "" {
			details = append(details, okStyle.Render("Goal       ")+oneLine(outputText(selected.Success)))
		} else {
			details = append(details, mutedStyle.Render("Goal       g · How will you tell it works?"))
		}
		if limit < len(details)+2 {
			details = []string{pendStyle.Render("Role · " + displayedRole(selected.By))}
			if hint := e.waitHint(selected); hint != "" {
				details = append(details, pendStyle.Render(hint))
			}
			if note := warningFor(selected); note != "" {
				details = append(details, warnStyle.Render(note))
			}
		}
		n := min(len(e.cards), max(1, limit-len(details)))
		start := max(0, min(e.cursor-n/2, len(e.cards)-n))
		var lines []string
		for i := start; i < start+n; i++ {
			item := e.selectedInfo(i)
			marker := "[✓]"
			if e.cards[i].omit {
				marker = "[ ]"
			}
			suffix := ""
			if item.Duplicate > 0 || item.Existing != "" {
				suffix = " · repeat"
			} else if len(item.AfterTasks) > 0 {
				suffix = " · waits"
			} else if len(item.Overlap) > 0 || len(item.Similar) > 0 {
				suffix = " · overlap"
			}
			if w < 40 {
				suffix = ""
			}
			line := fmt.Sprintf("%s %2d  %s", marker, i+1, taskName(item.Description))
			line = trunc(line, max(1, w-2-ansi.StringWidth(suffix))) + suffix
			switch {
			case i == e.cursor:
				lines = append(lines, selStyle.Render(fit("> "+line, w)))
			case e.cards[i].omit:
				lines = append(lines, mutedStyle.Render("  "+line))
			default:
				lines = append(lines, "  "+line)
			}
		}
		if space := limit - len(lines) - len(details); space > 1 {
			extra := strings.Split(ansi.Hardwrap(ansi.Wordwrap(outputText(selected.Description), w, ""), w, true), "\n")
			lines = append(lines, "")
			lines = append(lines, extra[:min(len(extra), space-1)]...)
		}
		return append(lines, details...)
	})
}

func (e *batchEditor) rolesView(w, h int) string {
	heading := []string{masthead("Choose an assistant", w, false, 0), titleStyle.Render(taskName(e.cards[e.cursor].item.Description))}
	hint := "↑↓ select · Enter this card · Shift+A all cards · Esc back"
	if w < 58 {
		hint = "Enter choose · Esc back"
	}
	footer := []string{warnStyle.Render(oneLine(outputText(e.message))), mutedStyle.Render(hint)}
	return panel(w, h, heading, footer, func(limit int) []string {
		n := max(1, limit/2)
		start := max(0, min(e.option-n/2, len(e.roles)-n))
		var lines []string
		for i := start; i < min(len(e.roles), start+n); i++ {
			role := e.roles[i]
			label := role.value
			switch label {
			case "":
				label = "Suggest by description"
			case "project":
				label = "Project routing"
			case "auto":
				label = "Let VibeQ assign"
			}
			label = displayedRole(label)
			if i == e.option {
				lines = append(lines, selStyle.Render(fit("> "+label, w)))
			} else {
				lines = append(lines, "  "+label)
			}
			lines = append(lines, mutedStyle.Render("    "+role.description))
		}
		return lines
	})
}

func (e *batchEditor) confirmView(w, h int) string {
	p := e.confirmation
	title := "Confirm batch · " + counted(len(p.Items), "card")
	hint := "Enter create cards · ↑↓ scroll · Esc change selections"
	if e.settings.Backlog {
		hint = "Enter save for later · ↑↓ scroll · Esc change selections"
	}
	if e.page == listHelp {
		title = "Batch controls"
		hint = "↑↓ scroll · Esc back"
	}
	if w < 54 {
		hint = "Enter confirm · Esc back"
		if e.page == listHelp {
			hint = "Esc back"
		}
	}
	top := []string{masthead(title, w, false, 0)}
	footer := []string{ruleStyle.Render(strings.Repeat("─", w)), mutedStyle.Render(hint)}
	return panel(w, h, top, footer, func(limit int) []string {
		var lines []string
		add := func(line string) {
			lines = append(lines, strings.Split(ansi.Hardwrap(ansi.Wordwrap(line, w, ""), w, true), "\n")...)
		}
		if e.page == listHelp {
			for _, line := range []string{
				"Choose the work",
				"↑↓ select · Space include or leave out a card",
				"e edit request · g describe what success looks like",
				"a choose an assistant · Shift+A in that picker applies it to all",
				"x combine into the preceding included card and use its role",
				"w choose an existing request to wait for on just this card. Similar wording is a hint. Nothing is selected automatically.",
				"u undo the last card edit, move or assignment",
				"Shift+J / K move the selected card down or up",
				"o or Tab choose when to start",
				"Start together lets the worker fill its available slots.",
				"Run in order waits for the previous card to merge.",
				"Order possible overlaps waits only for earlier included cards sharing key words. These are hints based on descriptions.",
				"Set approval and delivery",
				"m switch between reviewing each plan and starting after planning",
				"p switch between manual local approval and project merge settings",
				"s switch between starting now and saving for later",
				"Enter review the final list. Enter again creates the cards.",
				"Ctrl+S review for Backlog · Esc return to the source text",
			} {
				add(line)
			}
		} else {
			add(titleStyle.Render(e.timing() + " · " + e.order.label() + " · " + e.planning()))
			dest := p.Branch
			if p.Project != "" {
				dest = p.Project + " → " + dest
			}
			add("Target  " + oneLine(outputText(dest)) + " · " + p.Merge)
			if p.Priority != "normal" {
				add("Priority  " + p.Priority)
			}
			add(fmt.Sprintf("Checks  %s · Up to %d tasks at once", p.Checks, p.Parallel))
			for _, id := range e.settings.After {
				add("All cards wait for " + e.earlier(id))
			}
			if n := len(e.cards) - len(p.Items); n > 0 {
				add(mutedStyle.Render(counted(n, "card") + " left out"))
			}
			for _, item := range p.Items {
				lines = append(lines, "")
				add(titleStyle.Render(fmt.Sprintf("#%d  ", item.Number)) + outputText(item.Description))
				by := displayedRole(item.By)
				if len(item.After) > 0 {
					by += " · wait for " + cardNumbers(item.After) + " to merge"
				}
				add(pendStyle.Render(by))
				for _, id := range item.AfterTasks {
					add(pendStyle.Render("Wait for " + e.earlier(id)))
				}
				add(mutedStyle.Render(item.Reason))
				if item.Success != "" {
					add("Goal · " + outputText(item.Success))
				}
				if note := warningFor(item); note != "" {
					add(warnStyle.Render(note))
				}
			}
		}
		e.scroll = min(e.scroll, max(0, len(lines)-limit))
		if len(lines) > limit {
			footer[0] = mutedStyle.Render(fmt.Sprintf("Lines %d–%d of %d", e.scroll+1, e.scroll+limit, len(lines)))
		}
		return lines[e.scroll:]
	})
}
