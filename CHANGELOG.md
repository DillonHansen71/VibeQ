# VibeQ changelog

## Unreleased

### Added

- The empty board gives a request example and shows who approves the plan and merge. Find actions with **F1** or `/help`. Search by goal, browse topics and open a screen or picker without losing a draft. Press **?** on a card for shortcuts. Narrow task screens wrap controls onto two lines and keep **Esc** visible.
- See running and waiting calls with `/limits` or `vibeq assistants`. Set simultaneous calls and time per assistant in the terminal. Limits are optional and apply across roles in the project. Restarting the worker clears any leftover call records.
- Turn a list into up to 50 requests with [**/batch**](docs/batches.md) or `vibeq batch`. Review roles, goals, repeats and timing. Press **w** to make just one card wait for an existing request. Find the group in **/batches** and press **i** for its decisions. See who sent each group, question or merge request. Use `vibeq batches` or add `--batch` to `inbox` or `queue` in scripts. Bots can preview lists, set `after_tasks` per card and filter `vibeq_list` by batch or status with totals across pages.
- Connect [Grok Build, a local assistant or Grok Bot](docs/bots.md) with `/bots` or `vibeq mcp`. Grant delegation, discussion, patch access and approvals separately. Connections start off. New Grok Build settings files can stay local. Verify that the tools Grok Build finds match your selected permissions. Grok Bot needs your own HTTPS gateway.
- Use `/notify` for optional, count-only desktop alerts while the worker runs. Alert and bot preferences live in your personal configuration folder outside the project.

- Open [the merge queue](docs/merges.md) with `/queue`, **Tab** in Needs me, or `vibeq queue`. Use **Ctrl+O**, `/after` or `submit --after` to wait for other requests to merge. Change the order before work starts with **w** or `vibeq after`.
- Compare pending edits to the same files with `/overlaps`, **o** in the merge queue or `vibeq overlaps`. **Tab** switches between the saved versions of a file.
- Choose `/conflicts` to prepare private fixes automatically or press **x** on a local conflict. Compare all three versions with **d**. Use `vibeq propose` and `vibeq diff` from the CLI. If another change merges first, VibeQ flags the previous fix. Press **x** to update it and review again before approval.
- Use `/board` to manage requests by stage, **Ctrl+S** to save a request for later and **s** or `vibeq start` to start it. Press **f** or use `/filter` to narrow the board or list by state, requester, assistant, branch, batch or text. Use double quotes for phrases or paste the first four or more characters of a card or batch ID. Narrow boards give titles more room.
- Before work starts, use `/manage`, **z** or `vibeq manage` to pause, prioritize, reassign, cancel or restore a card. Choose `/priority` or `--priority` for a new request or batch. Existing cards start at normal priority.
- Search by file, person, decision, check, date or PR with **Ctrl+F**, `/history` or `vibeq history`. Reopen a discussion by number with `/discussion` or `vibeq discussion`. Bots need the optional **Read past discussions** permission. Link follow-ups with **f** or `submit --follow-up` and visit related requests with **Shift+R**.
- Local bots can submit with `--from` and `--request-id` to prevent duplicates, save work with `--backlog`, wait for a task with `show`, and use `inbox`, `reply` and `accept` for individual decisions. Existing project databases upgrade automatically.
- Press **t** in a task for its timeline or use `/recap` and `vibeq recap` to catch up across the project. Marking updates seen saves your place and leaves pending decisions open. Bots can resume independently with `vibeq events`. Activity starts recording when the project first opens with this version.
- Link several pull requests with **p** or `vibeq pr`. Find them in `/prs` and use **Ctrl+G** or `pr sync` to refresh GitHub reviews and checks.
- Choose `/deliver` or `submit --deliver` to open independent GitHub PRs and optionally wait for verified merges. Approve each publication, request a revision, inspect outside edits or choose a merge method. Use **PgUp** and **PgDn** to read GitHub confirmations without changing the selection. [Set up GitHub reviews](docs/github.md) with GitHub CLI. The default project workflow stays the same.

- Open **Needs me** with `/inbox` or **i** to see questions and manual merge approvals from every branch. Tasks that need input show a plain-language question from the planning assistant. Press Enter to discuss it and agree on the next step by message or with **a**. Each question keeps its own history across restarts. Custom planning commands can handle these turns with `VIBEQ_PLAN_KIND=discussion`.

- VibeQ now works on two prompts at once by default and merges one ready change at a time across the project. Use `/parallel` to change the work limit while tasks run, and `/merge` to choose automatic or manual merge approval for new Vibes and Vibing tasks.

- The main screen shows project token usage by model. Open `/tokens` for the full list and `/prompts` to customize planning, work, validation, and rework instructions for new tasks.

- The README and TUI share a synthesizer-inspired VibeQ logo. The terminal uses a compact mark on small screens, distinct task status symbols, and an activity meter you can toggle with `/motion`.

- Select a mode with `/mode` or `--mode`. Vibes asks you to approve or discuss harness-generated implementation and repair plans. Vibing starts automatically and asks for guidance after its repair budget is exhausted. Vibe Maxing accepts plans, skips validation, and merges automatically. Existing `vibe-max` commands still work. Type `/` for keyboard completion.
- Press **v** in a task for a quick review of changes, checks and suggestions for trying it. Formatting, placeholders, missing and skipped checks are labeled. Custom commands can report `VIBEQ_SUMMARY`, `VIBEQ_TRY` and `VIBEQ_NOTE`. Use **d** for edits, **o** for live output across subtasks and **l** for activity.
- Request edits before a manual local merge with **e** or `vibeq request-changes`. A failed revision keeps the previous version. Both outcomes require fresh approval. Bots need the optional `revise` permission.
- Use `vibeq version`, `vibeq update --check`, and `vibeq update` to inspect and update an installation. The TUI checks for updates at startup. Stable installations follow Git version tags, and `--channel main` follows the source branch.
- Choose `/assign` or `submit --assign` for a one-time role or automatic assignment into dependent subtasks. Custom planners can handle `VIBEQ_PLAN_KIND=assignment`. Approve ready children from the TUI and see how many have landed. Open `/setup` or run `vibeq setup` to choose an installed assistant for each job or add one by executable name. Setup reads model-specific effort choices from Grok, OpenCode, Claude Code, and Codex when available. Begin a request with `Design:` to use the design assistant. [Choose your assistants](docs/work-profiles.md).
- Schedule prompts on a target branch and configure upstream fast-forwards, pushes, and local pull-request records. Completing an occurrence consumes its due time so automatic landing cannot immediately replay it.
- Added an installation walkthrough and a [guide to routing, landing, and recovery](docs/prompt-flow.md). Contributors and agents share [repository instructions](AGENTS.md) for maintaining this changelog.

### Fixed

- Changing conflict preferences or assistant limits before setup now keeps the assistant picker available on first launch.

- Merge approvals from the CLI now appear in task history and apply only to the selected revision. The terminal updates a pending merge message when that specific change lands.

- VibeQ keeps its private data out of the project change list, including in linked worktrees and when the first command reads a report.

- Vibes and Vibing review the repaired change and rerun known checks from earlier overlapping requests. Remaining conflict markers stop delivery in every mode. Identical edits already on the branch avoid a duplicate merge. Circular dependencies stop for input.
- Verification fails if a check changes the revision or tracked files. Checks can still create untracked reports. Summaries follow the selected PR version or approved conflict fix.
- Concurrent clients can open a new project together. A database upgrade runs as a single transaction. Project paths containing question marks, percent signs or number signs keep the database in the correct directory.
- Large boards load history in batches and draw only the visible rows. Idle refreshes reuse task data while following live output. Saved design requests now show the correct assistant before they start.

- Landing preserves the full reviewed change when a harness creates multiple commits. Validated Vibes and Vibing tasks now merge automatically, including into a single clean target checkout. The worker keeps that branch attached, preserves branches checked out by a harness in private worktrees, and resumes after local edits or a Git operation clear. Choose `/merge manual` to retain manual approval for new tasks.
- A submitted acceptance check runs on the combined result before the last required child lands. Retrying a blocked parent resumes its affected children.
- When a candidate fails verification and retries remain, a configured rework command can repair it. VibeQ verifies the repaired commit before offering to merge.
- Tasks waiting for child approval allow unrelated queued work to proceed.
- Task details and CLI status explain how to resolve a blocked merge. The TUI identifies checked-out targets and keeps the selected task visible as the terminal resizes. A failed submission preserves the draft and its one-time check. A successful submission clears both.
