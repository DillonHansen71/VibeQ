# Advanced setup with custom commands

For the guided setup, open VibeQ and choose `/setup`. This reference covers projects that supply their own commands. With a saved `team`, VibeQ generates the planning, general work, review, and repair commands from your choices. Custom acceptance checks and routing are still available.

To have Claude implement frontend changes and Codex handle general work, give the frontend profile a `work` command and configure a router to select it. Planning, review, and repair can each run a different command. These settings live in the target repository’s `.vibeq/config.json` and are captured when you submit a task.

## Set up Claude for frontend work

1. Install and sign in to Claude Code and Codex CLI as the user running the worker. The example also uses Python 3, Git, and a POSIX shell.
2. Run `vibeq init` at the root of your target repository. Merge the `profile`, `profiles`, and `commands` settings from the [example config](examples/custom-commands/config.json) into `.vibeq/config.json`. Replace both occurrences of `YOUR_CODEX_MODEL` with a model ID available to your Codex account. The example uses Claude’s `opus` and `sonnet` aliases. Pick model and effort combinations supported by your installed CLIs. [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference) · [Codex CLI reference](https://developers.openai.com/codex/cli/reference/)
3. Create `scripts/vibeq/` in the target repository. Save the [router](examples/custom-commands/route.py) as `scripts/vibeq/route.py` and the [review script](examples/custom-commands/review.sh) as `scripts/vibeq/review.sh`. Commit the scripts on the target branch before submitting. Routing runs from the project directory and review runs in a private checkout of the candidate. VibeQ keeps `.vibeq/` local.
4. Set `commands.acceptance` to your project’s test command. The example runs `git diff --check`, which checks whitespace. For a frontend project with an npm test script, you could use `["sh", "-c", "npm ci && npm test"]` so dependencies are installed in the private worktree.

Try a task in Vibes mode to see the assignment before work begins. Run these commands from the target repository on the intended branch.

```sh
vibeq submit --mode vibes '[ui] Add a visible keyboard focus indicator to the navigation links'
vibeq worker --once
vibeq status
```

The proposal includes `Work profile: frontend`. Open the task in the TUI to discuss or approve it. From the CLI, use `vibeq approve <task-id>` and run `vibeq worker --once` again if you use a one-shot worker. Submitting the same prompt without the `[ui]` prefix selects `general`. The prefix is a convention implemented by the example router. Change its matching rule to suit your team. With no router configured, all tasks use the top-level `profile`.

## Choose the harness, model, and effort for each phase

| Phase | Where to configure it | What the example runs |
| --- | --- | --- |
| Routing | `commands.route` reads `VIBEQ_PROMPT` and prints routing JSON. Its `profile` value selects a work profile by name. | A Python rule selects `frontend` for `[ui]`. All other prompts use the default profile. |
| Planning, including repair plans | `commands.plan` reads the planning request from stdin and prints the proposal to stdout. Its arguments select the harness, model, and effort. | Claude in Plan mode, Opus, high effort. |
| Implementation | The selected profile’s `work` array takes precedence over `commands.work`. Keep a project-wide `commands.work` entry even when using profiles. | Frontend uses Claude Sonnet at high effort. General work uses the chosen Codex model at medium effort. |
| Model review | `commands.review` runs against the candidate. The worker expects exit status zero for a pass and a clean worktree. | Claude Sonnet at medium effort. The review script prints the verdict and exits successfully only for an exact `PASS`. |
| Acceptance and landing checks | `commands.acceptance` or the task’s `--check`; a routed deliverable can also specify its own `check`. | Git checks the diff. Use the project’s test runner for behavioral coverage. These checks require no model or effort setting. |
| Applying a repair | `commands.rework` sets a project-wide repair command. Omit it to use the affected profile’s work command for validation repairs, falling back to `commands.work`. | Claude Sonnet at medium effort repairs both general and frontend work. Remove `commands.rework` to send frontend repairs back to Sonnet at high effort and general repairs back to Codex. |
| Merge | The worker prepares and lands the Git commit. Choose [how to handle local conflicts](merges.md) in `/conflicts`. | Git handles delivery. |

**Command-based configurations without a saved team.** For work, review, and repair, change the executable and flags in the command array or script that the worker launches. In a profile, `harness`, `model`, and `effort` describe the assignment saved for routed children. Keep those labels aligned with the executable. For example, to lower frontend work to medium effort, change both `profiles[].effort` and the `--effort` argument in that profile’s `work` command. The `phases.work`, `phases.verification`, and `phases.rework` harness entries in the generated config do not select those executables.

**Using the native planner.** To use Codex’s native Plan mode, remove `commands.plan` and set `phases.planning.harness` to `"codex"`. Its app-server session uses the model and reasoning effort returned by Codex at startup. Set those defaults with `model` and `model_reasoning_effort` in your Codex configuration. When no explicit planning harness is selected, the worker consults the assigned profile’s harness before falling back to the work executable or discovery. An explicit `commands.plan` takes precedence over this selection. [Codex configuration reference](https://developers.openai.com/codex/config-reference/)

**Passing the prompt.** VibeQ executes argument arrays directly. The example work and repair commands use `sh -c` to pipe the quoted `VIBEQ_PROMPT` into the CLI. This includes the accepted plan for work or the failure evidence and proposal for a validation repair. A literal `"$VIBEQ_PROMPT"` in an argument array is passed through without shell expansion.

For prompts that need both frontend and backend changes, have the router emit two deliverables with their own profile names, prompts, and checks. Use `depends_on` when one must land first. Inspect routed child assignments with `vibeq status --json`. Vibes and Vibing run the configured verification steps. Vibe Maxing skips them. [Routing and acceptance checks](prompt-flow.md#routing)

## Other project settings

| Setting | Use |
| --- | --- |
| `phases.planning.harness`, `commands.plan` | Select the planning harness, or supply a planner command that reads the request from stdin and prints its proposal to stdout. The worker runs it in a private checkout of the task revision. |
| `commands.route`, `profiles[].work` | Split a prompt into deliverables and choose work commands by profile. Discovery lists installed harnesses. Configure the executable in the command array to run one. |
| `auto_merge` | Defaults to `true`. Set to `false` before submission to approve validated merges manually. Tasks submitted by an older worker retain their original approval behavior. |
| `retry_limit` | Vibing’s automatic repair budget per affected task or child. The default is one. It also limits retries of failed work commands. |
| `assistant_limits` | [Choose limits in the terminal](../README.md#see-which-assistants-are-busy) or use program names, for example `{"codex":{"parallel":1,"minutes":15}}`. Zero or omitted means no separate call cap and a ten-minute timeout. The worker reads this setting live. |
| `conflict_policy`, `commands.rework` | The default `needs_input` pauses on a merge conflict. Choose `propose` to prepare a private fix and wait for approval. `commands.rework` executes approved repairs and falls back to the assigned work command when unset. The `rework` conflict policy also enables configured conflict repair in manual-merge workflows and Vibe Maxing. |
| `remote.url`, `remote.base`, `remote.upstream` | Opt into fetching an upstream base and fast-forwarding an available target during a childless parent merge. |
| `remote.push`, `remote.pr` | With a configured URL, push the target branch or record PR metadata in SQLite. The PR option writes a local record. |

Planning supports Codex (a read-only app-server session in native Plan mode), Claude and Grok (plan permission mode), OpenCode (the plan agent), and Cursor Agent (plan mode). Select one explicitly with `phases.planning.harness` if several are installed. Custom planners receive `VIBEQ_TASK_CONTEXT` and `VIBEQ_PLAN_REQUEST`.

Work commands receive the accepted instructions in `VIBEQ_PLAN` and as part of `VIBEQ_PROMPT`. Use `VIBEQ_TASK_PROMPT` for the work prompt without the appended plan. Harness commands receive `VIBEQ_PROMPT`, `VIBEQ_TASK_ID`, `VIBEQ_BRANCH`, `VIBEQ_BASE`, and `VIBEQ_COMMIT`. Child commands also receive `VIBEQ_PARENT_ID` and `VIBEQ_PROFILE`. A work or rework command can print `VIBEQ_SUMMARY=<one-line outcome>` to show its summary above the changed files in task details. A command can print `VIBEQ_TOKENS=N` to report token usage. VibeQ groups these counts by the model saved for the phase, using **Unknown model** when it has no attribution. Native assistant totals use each harness’s reporting convention. Codex uses the total displayed by its CLI, and Claude Code and Grok include reported cache activity. `/prompts` adds project guidance to the effective phase prompt. Custom planners receive the full instructions on standard input and in `VIBEQ_PLAN_REQUEST`.

## Help people review a change

Guided work assistants receive a request for a short handoff. Custom work and repair commands can supply the same optional lines at the end of successful output.

```text
VIBEQ_SUMMARY=Added a weekly delivery choice.
VIBEQ_TRY=Choose Weekly, save and reopen Settings. Weekly should still be selected.
VIBEQ_NOTE=Check the label on a small screen.
```

Use one plain line per field. VibeQ takes the last nonempty value for each field from the selected result. Keep messages under 240 characters and free of secrets, commands and private paths. People can see them in task reviews and history. A connected assistant can read them for its own work. VibeQ never runs the suggestions or counts them as passing checks.

For a local edit requested before merge, the worker uses the repair command, falling back to the assigned work command. It starts with the previous candidate checked out. `VIBEQ_REVISION` contains the new guidance, also included in `VIBEQ_PROMPT`. The worker reviews and checks a fresh version in private. Older reviewed versions stay under `refs/vibeq/versions/`.

## Respond to a paused task with a custom planner

VibeQ uses the planning assistant selected in setup for input conversations. If you supply `commands.plan`, the command receives the request on standard input and in `VIBEQ_PLAN_REQUEST`. For `VIBEQ_PLAN_KIND=plan`, return a plain-text plan as before. For `VIBEQ_PLAN_KIND=discussion`, return a JSON object. The request includes the permitted actions, the original evidence, and the conversation.

```json
{"message":"The two versions use different headings. Would you like to keep both?","action":"resolve_conflict","proposal":"Keep the new title and use the previous heading as the subtitle.","agreed":false}
```

Leave `action` and `proposal` empty when you need another answer. Set `agreed` to true only when the latest user message accepts the preceding proposal as written. An unavailable planner or unreadable response leaves the request open.
