package engine

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"vibeq/internal/config"
	"vibeq/internal/store"
)

var listMarker = regexp.MustCompile(`^([ \t]*)(?:[-*+•]|[0-9]{1,4}[.)])[ \t]+(?:\[ \][ \t]+)?(.+)$`)

// SplitRequests understands ordinary lines, numbered lists and Markdown
// checkboxes. Wrapped explanations and nested lists stay with their item.
// No lines from the original text become instructions to the application.
func SplitRequests(text string) []BatchItem {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	// Pasted lists are often indented as a block.
	margin := len(text)
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			margin = min(margin, len(line)-len(strings.TrimLeft(line, " \t")))
		}
	}
	var out []BatchItem
	indent := -1
	for _, line := range lines {
		line = strings.TrimRight(line[min(margin, len(line)):], " \t")
		if line == "" {
			continue
		}
		if match := listMarker.FindStringSubmatch(line); match != nil && (indent == -1 || len(match[1]) <= indent) {
			indent = len(match[1])
			out = append(out, BatchItem{Description: strings.TrimSpace(match[2])})
		} else if len(out) > 0 && (indent >= 0 || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			out[len(out)-1].Description += "\n" + strings.TrimSpace(line)
		} else {
			out = append(out, BatchItem{Description: strings.TrimSpace(line)})
		}
	}
	return out
}

func normalizedPrompt(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

var wordRE = regexp.MustCompile(`[\pL\pN_]+(?:[./-][\pL\pN_]+)*`)
var genericWords = strings.Fields("to in for a is it be if at on of use new and the add an this that with from also should keep let allow make must fix support improve update show change create ensure people user users project please when need want view app page work existing current where after check make sure could would only more better tests test save allow option options request easy")

func keywords(text string) map[string]bool {
	words := map[string]bool{}
	for _, word := range wordRE.FindAllString(strings.ToLower(text), -1) {
		if utf8.RuneCountInString(word) < 3 || slices.Contains(genericWords, word) {
			continue
		}
		words[word] = true
	}
	return words
}

// Overlap is an advisory lexical hint. It cannot predict the actual diff,
// and must never create a dependency or edit a prompt on its own.
func likelyOverlap(a, b map[string]bool) bool {
	common := 0
	for word := range a {
		if !b[word] {
			continue
		}
		common++
		if common >= 2 || strings.ContainsAny(word, "./") || utf8.RuneCountInString(word) >= 7 || min(len(a), len(b)) <= 2 {
			return true
		}
	}
	return false
}

// SimilarRequests ranks open work by shared wording. The caller chooses
// the scope and destination before supplying prompts. Return IDs only, so
// a batch preview never copies another task's description into the response.
func SimilarRequests(text string, open map[string]string) []string {
	return similarRequests(keywords(text), openTerms(open))
}

func openTerms(open map[string]string) map[string]map[string]bool {
	byID := make(map[string]map[string]bool, len(open))
	for id, prompt := range open {
		description, _, _ := strings.Cut(prompt, "\nSuccess looks like this\n")
		byID[id] = keywords(description)
	}
	return byID
}

func similarRequests(terms map[string]bool, candidates map[string]map[string]bool) []string {
	var ids []string
	scores := map[string]int{}
	for id, words := range candidates {
		if !likelyOverlap(terms, words) {
			continue
		}
		for term := range terms {
			if words[term] {
				scores[id]++
			}
		}
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b))
	})
	return ids
}

func (t target) suggest(b Batch, open map[string]string) BatchPreview {
	preview := BatchPreview{
		Priority: cmp.Or(b.Common.Priority, "normal"),
		Branch:   t.branch, Mode: b.Common.Mode, Delivery: cmp.Or(t.request.Delivery, "local"), Project: t.project, Backlog: b.Common.Backlog,
		Checks: t.batchChecks(), Merge: t.batchDelivery(), Parallel: t.cfg.ParallelTasks, Items: make([]PlannedItem, 0, len(b.Items)),
	}
	known := make(map[string]string, len(open))
	for id, prompt := range open {
		key := normalizedPrompt(prompt)
		if known[key] == "" || id < known[key] {
			known[key] = id
		}
	}
	active := openTerms(open)
	seen := map[string]int{}
	words := make([]map[string]bool, 0, len(b.Items))
	for i, item := range b.Items {
		key := normalizedPrompt(item.Prompt())
		proposed := PlannedItem{BatchItem: item, Number: i + 1, Existing: known[key], Duplicate: seen[key]}
		if seen[key] == 0 {
			seen[key] = i + 1
		}
		proposed.Assignee, proposed.By, proposed.Reason = t.suggestRole(item)
		terms := keywords(item.Description)
		for _, id := range similarRequests(terms, active) {
			if id != proposed.Existing {
				proposed.Similar = append(proposed.Similar, id)
				if len(proposed.Similar) == 3 {
					break
				}
			}
		}
		for j, earlier := range words {
			if likelyOverlap(earlier, terms) {
				proposed.Overlap = append(proposed.Overlap, j+1)
				preview.Items[j].Overlap = append(preview.Items[j].Overlap, i+1)
			}
		}
		words = append(words, terms)
		preview.Items = append(preview.Items, proposed)
	}
	return preview
}

func (t target) batchChecks() string {
	if t.request.Mode == config.VibeMax {
		return "Review and checks skipped"
	}
	review := "Review"
	if config.Placeholder(t.cfg.Commands.Review) {
		review = "Review placeholder"
	}
	check := "project check"
	acceptance := t.cfg.Commands.Acceptance
	if t.request.Check != "" {
		check = "one-time check on each request"
		acceptance = []string{"sh", "-c", t.request.Check}
	}
	if config.Placeholder(acceptance) {
		check = "check placeholder"
	} else if slices.Equal(acceptance, []string{"sh", "-c", config.FormattingCheck}) {
		check = "formatting only"
	}
	return review + " · " + check
}

func (t target) batchDelivery() string {
	switch t.request.Delivery {
	case store.DeliverGitHub:
		return "Approve PRs · wait for GitHub merges"
	case store.DeliverReview:
		return "Approve PRs · finish when open"
	}
	merge := "Approve each local merge"
	if t.cfg.AutoMerge || t.request.Mode == config.VibeMax {
		merge = "Automatic local merges"
	}
	if t.cfg.Remote.Push || t.cfg.Remote.PR {
		merge += " · project publishing enabled"
	}
	return merge
}

var designWords = []string{"layout", "theme", "colors", "colour", "button", "buttons", "spacing", "navigation", "sidebar", "typography", "styling", "frontend", "css", "visual", "responsive", "dark mode", "mobile screen", "settings page", "settings screen", "on a phone"}

func (t target) suggestRole(item BatchItem) (string, string, string) {
	cfg := t.cfg
	display := func(name string) string {
		p := findProfile(cfg, name)
		if p.Harness == "" || p.Harness == "command" {
			return name
		}
		return fmt.Sprintf("%s · %s", name, filepath.Base(p.Harness))
	}
	switch item.Assignee {
	case "auto":
		return "auto", "Let VibeQ assign", "The planner can choose a role or split this card into parts."
	case "", "project":
	default:
		return item.Assignee, display(item.Assignee), "You selected this role."
	}
	if _, ok := cfg.Team["frontend"]; ok {
		if config.FrontendRequest(item.Description) {
			return "", display("frontend"), "This request uses the project's design shortcut."
		}
		if item.Assignee == "" && len(cfg.Commands.Route) == 0 {
			description := " " + strings.Join(wordRE.FindAllString(strings.ToLower(item.Description), -1), " ") + " "
			for _, word := range designWords {
				if strings.Contains(description, " "+word+" ") {
					return "frontend", display("frontend"), fmt.Sprintf("“%s” matches your design and frontend role.", word)
				}
			}
		}
	}
	if len(cfg.Commands.Route) > 0 {
		return "", "Project routing", "Your project chooses the role and any parts when work starts."
	}
	return "", display(cfg.Profile.Name), "This is your general work assistant."
}
