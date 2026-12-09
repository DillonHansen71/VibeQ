# vibeQ

vibeQ is a terminal UI and CLI for turning a prompt into a change on a local Git branch. A worker plans and implements the change in private worktrees. The mode controls when you review a plan, how the worker handles failed checks, and when it merges. A prompt routed into several deliverables has one merge per subtask.

## Choose how carefully VibeQ works

| Mode | Before implementation | If validation fails | Merge |
| --- | --- | --- | --- |
| **Vibes** — most careful | The harness proposes a plan using the codebase and recent task history. Read it, discuss changes, and approve it before work starts. | The worker shows what failed and proposes a repair. You can discuss it or approve it before the worker edits the candidate. The worker validates the result again. | Automatic after checks pass by default. |
| **Vibing** — default | The harness plans and starts work automatically. | The worker tries up to `retry_limit` automatic repairs per affected task or child (default **1**). If validation still fails, you get the failure and a rework plan to discuss or approve. Set the limit to **0** for immediate input. | Automatic after checks pass by default. |
| **Vibe Maxing** — most reckless | The worker accepts the plan and starts immediately. | Model review and acceptance checks are skipped, including checks on the landing commit. A broken change can land. | Automatic, even when `auto_merge` is false. |

Open `/mode` in the TUI, or pass `--mode vibes`, `--mode vibing`, or `--mode vibe-maxing` to `submit`. The older `vibe-max` spelling also works. All three modes preserve local edits and respect Git delivery blockers.

## Install and update

From a VibeQ source checkout containing the updater, install a persistent binary with Git and Go 1.26.10 or later. Add `$HOME/.local/bin` to your shell's `PATH` if needed.

```bash
mkdir -p "$HOME/.local/bin"
GOBIN="$HOME/.local/bin" go install ./cmd/vibeq
vibeq version
```

The interactive TUI checks the VibeQ GitHub repository in the background on startup. When an update is available, a notice appears in the header. Offline launches still work. Set `VIBEQ_NO_UPDATE_CHECK=1` to disable startup checks. Manual commands work from any directory.

| Command | Behavior |
| --- | --- |
| `vibeq version` | Show the installed version and commit when available. An untagged source build can report a development version. |
| `vibeq update --check` | Check the installed channel and print the result. |
| `vibeq update` | Fetch the selected commit into a temporary directory, run its tests, build it, verify its version, and atomically replace the executable. Requires Git, Go, and write access to the binary's directory. |
| `vibeq update --channel main` | Install the current GitHub `main` commit and follow that channel. Use `--channel stable` to switch back to tagged releases. Both accept `--check`. |

The default channel is **stable**. Reopen the TUI after an update. Workers running a version with the updater reload the replacement binary when their queues become idle. For the first upgrade from an older version, stop any old workers when idle and reopen the TUI. Older binaries need a one-time source install to acquire the update command.

### Publish a version on GitHub

Commit and push the version you want to distribute to `DillonHansen71/VibeQ`, then push a new stable Git tag pointing to that commit. For example, from the reviewed first release commit:

```bash
git tag -a v0.1.0 -m "VibeQ v0.1.0"
git push origin v0.1.0
```

Stable clients select the highest published `vMAJOR.MINOR.PATCH` tag by numeric version. Publish a new tag for each release. Prerelease tags are ignored. The Git tag and its commit provide the version information, so GitHub Releases, binary assets, a version file, and changes to the Go module path are optional. With no stable tags, the stable check reports that there are no releases. The main channel follows commits pushed to `main`.

## Try it with the default harness

From the vibeQ source checkout, use Git and Go 1.26.10. This example requires a signed-in planning harness or a configured `commands.plan`. It assumes an initial Git commit, the default configuration, a fresh branch name, and no worker already running. It creates a target branch without switching your checkout to it.

```bash
go build -o vibeq ./cmd/vibeq
./vibeq init
git branch vibeq-demo
./vibeq submit --branch vibeq-demo --check 'test -s .vibeq-change.md' 'Add a short change note'
./vibeq worker --once
./vibeq status
git show vibeq-demo:.vibeq-change.md
```

The default work command writes the prompt and accepted plan into `.vibeq-change.md`, and the worker commits it. The worker verifies and lands the task in one run. The final Git command shows the committed note. Replace `commands.work` in `.vibeq/config.json` to run your own harness. Set `commands.review` and `commands.acceptance` to your review and test commands. Both default to `true`.

## Use the TUI

Run `./vibeq` in a terminal. It opens the prompt and starts a background worker. Closing the TUI leaves the worker processing queued work. Its output goes to `.vibeq/worker.log`.

Type `/` to browse commands. Type `/mo` and press Tab, or enter `/mode`, to open the mode picker. The current mode is highlighted. Type to filter or use ↑/↓ to move, then press Enter to apply. Tab fills the highlighted suggestion into the prompt. Esc cancels the picker. The same controls work for `/branch`. You can also enter a full command such as `/mode vibes`. The selection applies to subsequent prompts in this TUI session.

1. **Choose a target.** The header starts on the current branch, or the first local branch on a detached HEAD. Use Ctrl+B to cycle branches or enter `/branch vibeq-demo` to select an existing branch by name. A clean target checkout receives the landing while staying on the same branch.
2. **Submit a prompt.** To set a one-time acceptance check, enter `/check test -s .vibeq-change.md`, then type your prompt and press Enter. A successful enqueue clears the prompt and check. A failed enqueue keeps both so you can retry. Enter `/check` alone to clear the override.
3. **Open a task.** Press Tab to focus the list, then Enter to see the task name, status, and changed files. Press `a` to accept a pending plan or `e` to discuss changes. Enter sends your feedback and the worker returns a revised proposal. Press `l` for phase and commit details, or `f` to submit a follow-up on the same branch in the same mode. When manual merging is enabled for Vibes or Vibing, use `m` on a ready task or selected child.
4. **Resolve a blocker.** Open a task marked `needs input` to read the reason and evidence. A merge conflict pauses automatic delivery for review. The worker waits while the target checkout has local changes or an active Git operation. It resumes when the checkout becomes available. Work and verification run in private worktrees. Retrying the parent resumes its blocked children too. Other runnable tasks can progress while one waits for approval.

| Key | Prompt | Task list | Task detail |
| --- | --- | --- | --- |
| Enter | Submit prompt or slash command | Open selected task | |
| Tab | Complete a suggestion or focus the list | Focus prompt | Select next ready child |
| Shift+Tab | | | Select previous ready child |
| Esc | Cancel the picker or focus the list | | Return to list |
| ↑ / ↓ or k / j | | Move selection | Scroll |
| a / e | | | Approve a plan / discuss changes |
| l / f | | | Toggle activity / submit a follow-up |
| m | | Request merge or open a routed parent | Request the displayed merge |
| r | | Retry selected parent | Retry parent |
| g | | Refresh | |
| Ctrl+B | Cycle target | Cycle target | |
| q | | Quit TUI | Return to list |
| Ctrl+C | Quit TUI | Quit TUI | Quit TUI |

Enter `/help` or `/h` for in-app help. Enter `/quit` or `/q` in the prompt to close the help pane.

## CLI reference

Use `./vibeq --repo /path/to/project <command>` to select another repository. From the source checkout, `go run ./cmd/vibeq status` also works.

| Command | Effect |
| --- | --- |
| `init` | Create the project configuration and local state directories. |
| `submit [--mode mode] [--branch name] [--check cmd] <prompt>` | Queue a parent and print its ID. Save the target tip, config snapshot, and optional acceptance override. |
| `worker [--once]` | Run the queue. With `--once`, process currently runnable work and exit. One worker holds the lock per project. |
| `status [--json]` | List parent IDs, states, branches, and prompts. JSON includes child IDs, phase evidence, input requests, and merge attempts. |
| `merge <id>` | Request the merge of a ready childless parent or an individual ready child. |
| `approve <id>` / `revise <id> <changes>` | Approve the initial or repair plan, or discuss changes. Use the child ID for a specific child’s repair. |
| `retry <id>` | Resolve open input for the specified parent or child and resume its blocked work. |
| `schedule add [--mode mode] [--branch name] [--timezone name] [--missed skip] [--name text] <prompt>` | Store a prompt and make its first occurrence due immediately. |

A schedule keeps one active parent while that parent is queued, running, or awaiting merge. Completing an occurrence consumes its due time. A later occurrence needs a later due time. The timezone and missed-run fields are stored as metadata. The current CLI offers no interval or calendar expression.

## Configure the worker

To send frontend work to Claude and general work to Codex, configure a router and give the frontend profile its own work command. The setup guide includes a complete configuration, a router, a review script, and the settings that control model and effort for each phase. [Set up work profiles and phase commands](docs/work-profiles.md)

Commands are argument arrays. Use `["sh", "-c", "..."]` for shell expressions. Settings are snapshotted when each task is submitted, so editing the file affects future tasks. This example keeps the demo work command and gives new tasks a file check by default.

```json
{
  "commands": {
    "work": ["sh", "-c", "printf '%s\\n' \"$VIBEQ_PROMPT\" > .vibeq-change.md"],
    "review": ["true"],
    "acceptance": ["test", "-s", ".vibeq-change.md"]
  }
}
```

| Setting | Use |
| --- | --- |
| `phases.planning.harness`, `commands.plan` | Select the planning harness, or supply a planner command that reads the request from stdin and prints its proposal to stdout. The worker runs it in a private checkout of the task revision. |
| `commands.route`, `profiles[].work` | Split a prompt into deliverables and choose work commands by profile. Discovery lists installed harnesses. Configure the executable in the command array to run one. |
| `auto_merge` | Defaults to `true`. Set to `false` before submission to approve validated merges manually. Tasks submitted by an older worker retain their original approval behavior. |
| `retry_limit` | Vibing’s automatic repair budget per affected task or child. The default is one. It also limits retries of failed work commands. |
| `conflict_policy`, `commands.rework` | The default `needs_input` pauses on a merge conflict. `commands.rework` executes approved repairs and falls back to the assigned work command when unset. The `rework` conflict policy also enables configured conflict repair in manual-merge workflows and Vibe Maxing. |
| `remote.url`, `remote.base`, `remote.upstream` | Opt into fetching an upstream base and fast-forwarding an available target during a childless parent merge. |
| `remote.push`, `remote.pr` | With a configured URL, push the target branch or record PR metadata in SQLite. The PR option writes a local record. |

Planning supports Codex (a read-only app-server session in native Plan mode), Claude and Grok (plan permission mode), and Cursor Agent (plan mode). Select one explicitly with `phases.planning.harness` if several are installed. Custom planners receive `VIBEQ_TASK_CONTEXT` and `VIBEQ_PLAN_REQUEST`.

Work commands receive the accepted instructions in `VIBEQ_PLAN` and as part of `VIBEQ_PROMPT`. Use `VIBEQ_TASK_PROMPT` for the work prompt without the appended plan. Harness commands receive `VIBEQ_PROMPT`, `VIBEQ_TASK_ID`, `VIBEQ_BRANCH`, `VIBEQ_BASE`, and `VIBEQ_COMMIT`. Child commands also receive `VIBEQ_PARENT_ID` and `VIBEQ_PROFILE`. A work or rework command can print `VIBEQ_SUMMARY=<one-line outcome>` to show its summary above the changed files in task details. A command can print `VIBEQ_TOKENS=N` to report token usage.

## Local state and development

Before contributing, read the [repository instructions](AGENTS.md). For custom agent harnesses, include that file in the agent's project context. The [changelog](CHANGELOG.md) records updates that matter to users and maintainers.

The project’s `.vibeq/` directory holds `config.json`, `vibeq.db`, private worktrees, the worker lock, and the worker log. Initialization adds `.vibeq/` to Git’s local exclude file. Run `go test ./...` from the source checkout to exercise the worker, Git landing, recovery, and TUI workflows.

![A submitted prompt becomes one or more reviewed candidates. Each approved change lands on the selected branch after the applicable checks pass.](docs/diagrams/overview.svg)

For routing JSON, the scope of each acceptance check, merge recovery, and diagram sources, see [How a prompt becomes a commit](docs/prompt-flow.md).
