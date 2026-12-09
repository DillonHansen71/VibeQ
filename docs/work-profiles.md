# Work profiles and phase commands

To have Claude implement frontend changes and Codex handle general work, give the frontend profile a `work` command and configure a router to select it. Planning, review, and repair can each run a different command. These settings live in the target repository’s `.vibeq/config.json` and are captured when you submit a task.

## Set up Claude for frontend work

1. Install and sign in to Claude Code and Codex CLI as the user running the worker. The example also uses Python 3, Git, and a POSIX shell.
2. Run `vibeq init` at the root of your target repository. Merge the `profile`, `profiles`, and `commands` settings from the [example config](examples/claude-frontend/config.json) into `.vibeq/config.json`. Replace both occurrences of `YOUR_CODEX_MODEL` with a model ID available to your Codex account. The example uses Claude’s `opus` and `sonnet` aliases. Pick model and effort combinations supported by your installed CLIs. [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference) · [Codex CLI reference](https://developers.openai.com/codex/cli/reference/)
3. Create `scripts/vibeq/` in the target repository. Save the [router](examples/claude-frontend/route.py) as `scripts/vibeq/route.py` and the [review script](examples/claude-frontend/review.sh) as `scripts/vibeq/review.sh`. Commit the scripts on the target branch before submitting. Routing runs from the project directory and review runs in a private checkout of the candidate. VibeQ keeps `.vibeq/` local.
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
| Merge | The worker prepares and lands the Git commit. Configured merge-conflict repair also requires an explicit `commands.rework`. | Git handles delivery. |

**Which settings actually take effect?** For work, review, and repair, change the executable and flags in the command array or script that the worker launches. In a profile, `harness`, `model`, and `effort` describe the assignment saved for routed children. Keep those labels aligned with the executable. For example, to lower frontend work to medium effort, change both `profiles[].effort` and the `--effort` argument in that profile’s `work` command. The `phases.work`, `phases.verification`, and `phases.rework` harness entries in the generated config do not select those executables.

**Using the native planner.** To use Codex’s native Plan mode, remove `commands.plan` and set `phases.planning.harness` to `"codex"`. Its app-server session uses the model and reasoning effort returned by Codex at startup. Set those defaults with `model` and `model_reasoning_effort` in your Codex configuration. When no explicit planning harness is selected, the worker consults the assigned profile’s harness before falling back to the work executable or discovery. An explicit `commands.plan` takes precedence over this selection. [Codex configuration reference](https://developers.openai.com/codex/config-reference/)

**Passing the prompt.** VibeQ executes argument arrays directly. The example work and repair commands use `sh -c` to pipe the quoted `VIBEQ_PROMPT` into the CLI. This includes the accepted plan for work or the failure evidence and proposal for a validation repair. A literal `"$VIBEQ_PROMPT"` in an argument array is passed through without shell expansion.

For prompts that need both frontend and backend changes, have the router emit two deliverables with their own profile names, prompts, and checks. Use `depends_on` when one must land first. Inspect routed child assignments with `vibeq status --json`. Vibes and Vibing run the configured verification steps. Vibe Maxing skips them. [Routing and acceptance checks](prompt-flow.md#routing)
