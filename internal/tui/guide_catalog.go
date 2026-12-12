package tui

// Guide entries describe intent first. Opening an entry can reveal a
// screen, picker or instructions, never approve work or submit a request.
type guideEntry struct {
	group, title, shortcut, action, description string
}

var guideGroups = []string{"All", "Delegate", "Organize", "Review", "History", "Settings", "Task"}

var guideEntries = []guideEntry{
	{"Organize", "Open the project board", "b", "/board", "Move between stages with the arrows. Enter opens a card. Tab returns to the prompt."},
	{"Review", "See what needs my decision", "i", "/inbox", "Review questions, conflicts and approvals from every branch. Enter opens the selected decision."},
	{"Delegate", "Turn a list into separate requests", "Ctrl+N", "/batch", "Paste a list and press Ctrl+S. Check the roles, goals and order before creating any cards."},
	{"Delegate", "Choose who works on the next request", "", "/assign", "Choose a role or let VibeQ assign and split the work. Pick Vibes to review the plan."},
	{"Organize", "Change, pause or cancel queued work", "z", "/manage", "Before a card starts, set its priority or change the assistant. Tab shows cancelled cards."},
	{"History", "Catch up since my last visit", "n", "/recap", "See decisions and finished work. Marking updates seen leaves questions open."},
	{"History", "Search requests, files and decisions", "Ctrl+F", "/history", "Tab switches between files, people, dates, checks, pull requests and more."},
	{"Organize", "Filter the board or list", "f", "/filter", "Find cards by state, requester, assistant, branch or batch. Esc on the board clears the filter."},
	{"Organize", "Follow a batch", "Shift+B", "/batches", "Open a group, then press s to start the remaining saved requests."},
	{"Delegate", "Save a single request for later", "Ctrl+S", "", "Type a request and press Ctrl+S. Select it in Backlog and press s when ready."},
	{"Delegate", "Connect Grok Bot or another assistant", "", "/bots", "Choose Grok Build, Grok Bot or a local assistant. Review permissions before enabling the connection."},
	{"Delegate", "Choose a finish line", "", "/deliver", "Keep delivery local, open GitHub pull requests or wait for verified merges."},
	{"Delegate", "Decide when I want to review a plan", "", "/mode", "Vibes asks first. Vibing starts after planning. Vibe Maxing skips validation and merges locally."},
	{"Organize", "Set the next request's priority", "", "/priority", "High priority gets the next available slot after prerequisites. Low lets other ready work go first."},
	{"Organize", "Wait for earlier requests", "Ctrl+O", "/after", "Select prerequisites with Space. Enter saves the order. Use w on a saved or queued card to edit it."},
	{"Organize", "See requests by branch", "b", "/list", "Use the arrows to choose work. Enter opens the selected request. Press b to switch to the board."},
	{"Review", "See the merge queue", "", "/queue", "Review the estimated order of local merges, GitHub reviews and waiting work."},
	{"Review", "Compare pending changes to shared files", "", "/overlaps", "See which requests edit the same file. Enter compares the edits and Tab switches between them. Shared files can still merge cleanly."},
	{"Review", "Choose how to handle merge conflicts", "", "/conflicts", "Ask when a conflict happens or prepare a private fix for approval. Compare a proposal with d."},
	{"Review", "Track several pull requests", "", "/prs", "Find linked PRs. Press p in a task to manage its links or review feedback."},
	{"Review", "Choose manual or automatic merges", "", "/merge", "Manual waits for approval. Automatic merges after checks for new Vibes and Vibing requests."},
	{"History", "Find a past conversation", "", "/discussion", "Search a discussion by words or timeline number. View it without answering an old question."},
	{"History", "See assistant token usage", "", "/tokens", "See recorded usage by model across all branches."},
	{"Settings", "Set up the project team", "", "/setup", "Choose assistants for planning, general work, design, review and repair."},
	{"Settings", "Choose how many tasks run together", "", "/parallel", "Set the project limit. Local merges still run one at a time."},
	{"Settings", "Check assistant activity and set limits", "", "/limits", "Set a time limit or choose how many calls one assistant can handle at once. Tab shows running and waiting tasks."},
	{"Settings", "Choose desktop notifications", "", "/notify", "Choose decisions only, include completions or keep alerts off."},
	{"Settings", "Choose the target branch", "Ctrl+B", "/branch", "Choose where new requests should land. Saved cards keep their original destination."},
	{"Settings", "Edit instructions for assistants", "", "/prompts", "Customize the guidance for a step. Ctrl+S saves changes for new requests."},
	{"Settings", "Turn activity animation on or off", "", "/motion", "Type /motion at the prompt to toggle the activity meter."},
	{"Settings", "Add a one-time check", "Advanced", "/check", "At the prompt, type /check followed by a trusted command. Type /check on its own to clear it."},
	{"Organize", "Return to the prompt or close VibeQ", "Tab · Ctrl+C", "", "Tab switches between prompt and cards. Ctrl+C exits the terminal. The worker continues in the background."},
	{"Task", "Read the quick review", "v", "v", "See the goal, changes, checks and suggestions for trying the result. Use d to inspect the edits."},
	{"Task", "Inspect changed files", "d", "d", "Preview the edits. Tab switches versions or parts when more than one is available."},
	{"Task", "Read the timeline", "t", "t", "Review changes and decisions. Tab switches between highlights and all steps."},
	{"Task", "Review pull requests", "p", "p", "Link a PR, refresh checks, read feedback or ask for edits."},
	{"Task", "Read recent output", "o", "o", "Expand the task output. Scroll up to pause and press Space to follow the latest lines."},
	{"Task", "Show detailed activity", "l", "l", "Toggle the record of attempts and checks for this task."},
	{"Task", "Create a follow-up", "f", "f", "Start a linked request. Enter queues it and Ctrl+S saves it for later."},
	{"Task", "Visit related work", "Shift+R", "R", "See the original request or its follow-ups. Esc takes you back."},
	{"Task", "Manage work before it starts", "z", "z", "Pause, resume, reassign or cancel a saved or queued request."},
	{"Task", "Choose what must merge first", "w", "w", "Edit the dependencies of a saved, paused or queued request."},
	{"Task", "Reply to a question or review a plan", "Enter · a", "", "Press Enter to discuss a question. Review the proposal before accepting with a."},
	{"Task", "Request edits or approve a local change", "e · m", "", "Read the edits first. Press e to request changes or m to approve the selected local merge."},
	{"Task", "Retry a blocked step", "r", "", "Read the failure and fix the cause first. Press r to retry a supported step."},
}
