# ![VibeQ](docs/art/vibeq.svg)

VibeQ helps you describe a change, choose an AI assistant to make it, and review the result in your project.

## Set up your project

1. Open `vibeq` in your project. On first launch, choose your assistants. To change your choices later, type **/setup**.
2. Choose **General work**, pick an installed assistant such as Grok, OpenCode, Claude Code, or Codex, and keep the default model and effort if you’re unsure. You’ll need the assistant installed and signed in on this computer.
3. Want Claude to handle the look of your app? Choose **Design and frontend → Claude Code**, then **Save settings**. Try **Design: Make the navigation easier to use on a phone.**

You can also choose separate assistants for planning, reviewing, and fixing a change. [Choose your assistants](docs/work-profiles.md)

## Choose how carefully VibeQ works

| Mode | Before implementation | If validation fails | Merge |
| --- | --- | --- | --- |
| **Vibes** — most careful | The harness proposes a plan using the codebase and recent task history. Read it, discuss changes, and approve it before work starts. | The worker shows what failed and proposes a repair. You can discuss it or approve it before the worker edits the candidate. The worker validates the result again. | Automatic after checks pass by default. |
| **Vibing** — default | The harness plans and starts work automatically. | The worker tries up to `retry_limit` automatic repairs per affected task or child (default **1**). If validation still fails, you get the failure and a rework plan to discuss or approve. Set the limit to **0** for immediate input. | Automatic after checks pass by default. |
| **Vibe Maxing** — most reckless | The worker accepts the plan and starts immediately. | Model review and acceptance checks are skipped, including checks on the landing commit. A broken change can land. | Automatic, even with manual merge approval selected. |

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

## Use the TUI

Run `./vibeq` in a terminal. It opens the prompt and starts a background worker. Closing the TUI leaves the worker processing queued work. Its output goes to `.vibeq/worker.log`.

The three bars in the VibeQ logo move gently while a task runs. Type `/motion` to turn the animation off or on for this session.

Type `/` to browse commands. Type `/mo` and press Tab, or enter `/mode`, to open the mode picker. The current mode is highlighted. Type to filter or use ↑/↓ to move, then press Enter to apply. Tab fills the highlighted suggestion into the prompt. Esc cancels the picker. The same controls work for `/branch`. You can also enter a full command such as `/mode vibes`. The selection applies to subsequent prompts in this TUI session.

1. **Choose a target.** The header starts on the current branch, or the first local branch on a detached HEAD. Use Ctrl+B to cycle branches or enter `/branch vibeq-demo` to select an existing branch by name. A clean target checkout receives the landing while staying on the same branch.
2. **Submit a prompt.** To set a one-time acceptance check, enter `/check test -s .vibeq-change.md`, then type your prompt and press Enter. A successful enqueue clears the prompt and check. A failed enqueue keeps both so you can retry. Enter `/check` alone to clear the override.
3. **Open a task.** Press Tab to focus the list, then Enter to see the task name, status, and changed files. Press Enter to discuss a pending plan, `a` to accept a proposal, or `e` to request a revised plan. Press `l` for phase and commit details, or `f` to submit a follow-up on the same branch in the same mode. When manual merging is enabled for Vibes or Vibing, use `m` on a ready task or selected child.
4. **Answer a paused task.** Open a task marked **needs input** to see the assistant’s question and proposed next step. Press **Enter** to reply. You can ask “Why is that needed?” or describe what you want changed. Once the proposal looks right, press **a** or reply “Yes, go ahead.” VibeQ saves the conversation and resumes the step you agreed on. Use **Tab** if different parts of the task need separate decisions. Press **l** for technical details or to revisit a finished conversation.

**Work on several prompts at once.** VibeQ starts up to **two tasks at once** by default. Each works in its own checkout. Extra tasks wait for a free slot, and a task waiting for your input frees its slot. Open `/parallel` to pick a limit, or enter a number such as `/parallel 4`. The change applies to this project immediately. Lowering the limit lets active tasks finish.

**Choose when to merge.** VibeQ merges one ready change at a time across the project while other tasks keep working. Open `/merge` and choose **auto** to merge after checks pass, or **manual** to approve each ready change with **m**. This choice applies to new Vibes and Vibing tasks. Vibe Maxing always requests its merge automatically.

**See project usage.** The main screen shows reported tokens across all tasks and branches, grouped by model. Open `/tokens` for the full breakdown. Older or custom tasks appear when they reported usage. Counts with no recorded model appear under **Unknown model**.

**Customize the phase prompts.** Type `/prompts`, choose **plan**, **work**, **validation**, or **rework**, and write instructions in your own words. For example, under **validation**, enter “Check that the form works using only the keyboard.” Press **Ctrl+S** to save for new tasks. **Ctrl+R** clears the instructions and **Esc** discards edits. VibeQ supplies the task, approved plan, and check results when each step needs them.

**Watch a task work.** Select the task and press Enter. Its latest output appears automatically and refreshes as the assistant or command writes. Press **o** to expand it, **↑** or **Page Up** to pause and read earlier lines, **Space** to follow the newest output, and **Esc** to return to the task. For tasks split into smaller jobs, each section names the job and step. You can reopen a completed task to read its recent output. Commands that buffer their own output appear when they flush it.

| Key | Prompt | Task list | Task detail |
| --- | --- | --- | --- |
| Enter | Submit prompt or slash command | Open selected task | Reply to the current question or send your message |
| Tab | Complete a suggestion or focus the list | Focus prompt | Select next question or ready child |
| Shift+Tab | | | Select previous question or ready child |
| Esc | Cancel the picker or focus the list | | Return to list |
| ↑ / ↓ or k / j | | Move selection | Scroll |
| a / e | | | Accept the proposed next step / request a revised plan |
| o | | | Expand recent command output |
| l / f | | | Toggle activity / submit a follow-up |
| m | | Request merge or open a routed parent | Request the displayed merge |
| r | | Retry selected parent | Retry the displayed step when the assistant is unavailable |
| g | | Refresh | |
| Ctrl+B | Cycle target | Cycle target | |
| q | | Quit TUI | Return to list |
| Ctrl+C | Quit TUI | Quit TUI | Quit TUI |

Enter `/help` or `/h` for in-app help. Enter `/quit` or `/q` in the prompt to close the help pane.

## CLI reference

Use `./vibeq --repo /path/to/project <command>` to select another repository. From the source checkout, `go run ./cmd/vibeq status` also works.

| Command | Effect |
| --- | --- |
| `setup` | Choose assistants, models, and effort in a guided screen. |
| `init` | Create the project configuration and local state directories. |
| `submit [--mode mode] [--branch name] [--check cmd] <prompt>` | Queue a parent and print its ID. Save the target tip, config snapshot, and optional acceptance override. |
| `worker [--once]` | Run the queue. With `--once`, process currently runnable work and exit. One worker holds the lock per project. |
| `status [--json]` | List parent IDs, states, branches, and prompts. JSON includes child IDs, phase evidence, input requests, and merge attempts. |
| `merge <id>` | Request the merge of a ready childless parent or an individual ready child. |
| `approve <id>` / `revise <id> <changes>` | Approve the initial or repair plan, or discuss changes. Use the child ID for a specific child’s repair. |
| `retry <id>` | Resolve open input for the specified parent or child and resume its blocked work. |
| `schedule add [--mode mode] [--branch name] [--timezone name] [--missed skip] [--name text] <prompt>` | Store a prompt and make its first occurrence due immediately. |

A schedule keeps one active parent while that parent is queued, running, or awaiting merge. Completing an occurrence consumes its due time. A later occurrence needs a later due time. The timezone and missed-run fields are stored as metadata. The current CLI offers no interval or calendar expression.

## Advanced project settings

Most people can use **/setup** for all assistant preferences. Projects with custom routing or test scripts can also use the [advanced command reference](docs/custom-commands.md).

## Local state and development

Before contributing, read the [repository instructions](AGENTS.md). For custom agent harnesses, include that file in the agent's project context. The [changelog](CHANGELOG.md) records updates that matter to users and maintainers.

The project’s `.vibeq/` directory holds `config.json`, `vibeq.db`, private worktrees, the worker lock, and the worker log. Initialization adds `.vibeq/` to Git’s local exclude file. Run `go test ./...` from the source checkout to exercise the worker, Git landing, recovery, and TUI workflows.

![A submitted prompt becomes one or more reviewed candidates. Each approved change lands on the selected branch after the applicable checks pass.](docs/diagrams/overview.svg)

For routing JSON, the scope of each acceptance check, merge recovery, and diagram sources, see [How a prompt becomes a commit](docs/prompt-flow.md).

### Publish a version on GitHub

Commit and push the version you want to distribute to `DillonHansen71/VibeQ`, then push a new stable Git tag pointing to that commit. For example, from the reviewed first release commit:

```bash
git tag -a v0.1.0 -m "VibeQ v0.1.0"
git push origin v0.1.0
```

Stable clients select the highest published `vMAJOR.MINOR.PATCH` tag by numeric version. Publish a new tag for each release. Prerelease tags are ignored. The Git tag and its commit provide the version information, so GitHub Releases, binary assets, a version file, and changes to the Go module path are optional. With no stable tags, the stable check reports that there are no releases. The main channel follows commits pushed to `main`.
