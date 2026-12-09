# VibeQ changelog

## Unreleased

### Added

- Tasks that need input now show a plain-language question from the planning assistant. Press Enter to discuss it and agree on the next step by message or with **a**. Each question keeps its own history across restarts. Custom planning commands can handle these turns with `VIBEQ_PLAN_KIND=discussion`.

- VibeQ now works on two prompts at once by default and merges one ready change at a time across the project. Use `/parallel` to change the work limit while tasks run, and `/merge` to choose automatic or manual merge approval for new Vibes and Vibing tasks.

- The main screen shows project token usage by model. Open `/tokens` for the full list and `/prompts` to customize planning, work, validation, and rework instructions for new tasks.

- The README and TUI share a synthesizer-inspired VibeQ logo. The terminal uses a compact mark on small screens, distinct task status symbols, and an activity meter you can toggle with `/motion`.

- Select a mode with `/mode` or `--mode`. Vibes asks you to approve or discuss harness-generated implementation and repair plans. Vibing starts automatically and asks for guidance after its repair budget is exhausted. Vibe Maxing accepts plans, skips validation, and merges automatically. Existing `vibe-max` commands still work. Type `/` for keyboard completion.
- Task details show the task name, status, changed files, and the outcome when a work command prints `VIBEQ_SUMMARY=<text>`. Task details now follow the selected task’s output as it runs, including its subtasks. Press `o` to expand recent output, `l` for activity, or `f` to submit a follow-up. Configure a native planning harness or `commands.plan` for new tasks.
- Use `vibeq version`, `vibeq update --check`, and `vibeq update` to inspect and update an installation. The TUI checks for updates at startup. Stable installations follow Git version tags, and `--channel main` follows the source branch.
- Route a prompt into dependent subtasks with separate work profiles and checks. Approve ready children from the TUI and see how many have landed. Open `/setup` or run `vibeq setup` to choose an installed assistant for each job or add one by executable name. Setup reads model-specific effort choices from Grok, OpenCode, Claude Code, and Codex when available. Begin a request with `Design:` to use the design assistant. [Choose your assistants](docs/work-profiles.md).
- Schedule prompts on a target branch and configure upstream fast-forwards, pushes, and local pull-request records. Completing an occurrence consumes its due time so automatic landing cannot immediately replay it.
- Added an installation walkthrough and a [guide to routing, landing, and recovery](docs/prompt-flow.md). Contributors and agents share [repository instructions](AGENTS.md) for maintaining this changelog.

### Fixed

- Landing preserves the full reviewed change when a harness creates multiple commits. Validated Vibes and Vibing tasks now merge automatically, including into a single clean target checkout. The worker keeps that branch attached, preserves branches checked out by a harness in private worktrees, and resumes after local edits or a Git operation clear. Choose `/merge manual` to retain manual approval for new tasks.
- A submitted acceptance check runs on the combined result before the last required child lands. Retrying a blocked parent resumes its affected children.
- When a candidate fails verification and retries remain, a configured rework command can repair it. VibeQ verifies the repaired commit before offering to merge.
- Tasks waiting for child approval allow unrelated queued work to proceed.
- Task details and CLI status explain how to resolve a blocked merge. The TUI identifies checked-out targets and keeps the selected task visible as the terminal resizes. A failed submission preserves the draft and its one-time check. A successful submission clears both.
