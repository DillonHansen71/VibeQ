# VibeQ changelog

## Unreleased

### Added

- Use `vibeq version`, `vibeq update --check`, and `vibeq update` to inspect and update an installation. The TUI checks for updates at startup. Stable installations follow Git version tags, and `--channel main` follows the source branch.
- Route a prompt into dependent subtasks with separate work profiles and checks. Approve ready children from the TUI and see how many have landed.
- Schedule prompts on a target branch and configure upstream fast-forwards, pushes, and local pull-request records.
- Added an installation walkthrough and a [guide to routing, landing, and recovery](docs/prompt-flow.md). Contributors and agents share [repository instructions](AGENTS.md) for maintaining this changelog.

### Fixed

- Landing preserves the full reviewed change when a harness creates multiple commits. A checked-out target blocks an upstream fast-forward and the final branch update.
- A submitted acceptance check runs on the combined result before the last required child lands. Retrying a blocked parent resumes its affected children.
- Tasks waiting for child approval allow unrelated queued work to proceed.
- The TUI identifies checked-out targets and keeps the selected task visible as the terminal resizes. A failed submission preserves the draft and its one-time check. A successful submission clears both.
