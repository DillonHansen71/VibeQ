# vibeQ

vibeQ is a terminal UI and CLI for turning a prompt into a reviewed change on a local Git branch. A worker runs your configured commands in a private worktree. When review and acceptance pass, you choose what to merge. A single deliverable has one merge to approve. A prompt routed into several deliverables has one merge per subtask.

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

From the vibeQ source checkout, use Git and Go 1.26.10. This example assumes an initial Git commit, the default configuration, a fresh branch name, and no worker already running. It creates a target branch without switching your checkout to it.

```bash
go build -o vibeq ./cmd/vibeq
./vibeq init
git branch vibeq-demo
./vibeq submit --branch vibeq-demo --check 'test -s .vibeq-change.md' 'Add a short change note'
./vibeq worker --once
./vibeq status
git show vibeq-demo:.vibeq-change.md
```

The default work command writes the prompt into `.vibeq-change.md`, and the worker commits it. The worker verifies and lands the task in one run. The final Git command prints `Add a short change note`. Replace `commands.work` in `.vibeq/config.json` to run your own harness. Set `commands.review` and `commands.acceptance` to your review and test commands. Both default to `true`.

## Use the TUI

Run `./vibeq` in a terminal. It opens the prompt and starts a background worker. Closing the TUI leaves the worker processing queued work. Its output goes to `.vibeq/worker.log`.

Type `/` to browse commands. Type `/mo` and press Tab, or enter `/mode`, to open the mode picker. The current mode is highlighted. Type to filter or use ↑/↓ to move, then press Enter to apply. Tab fills the highlighted suggestion into the prompt. Esc cancels the picker. The same controls work for `/branch`. You can also enter a full command such as `/mode vibes`. The selection applies to subsequent prompts in this TUI session. Vibes and Vibing tasks merge automatically after the configured checks pass and Git can apply the change cleanly. Vibe MAX requires explicit merge approval because it skips validation.

| Mode | Before work | After work |
| --- | --- | --- |
| Vibes | Review the proposed outcome, checks, and assignments. Open task details and press `a` to approve or `e` to type a revision. Enter sends it for another round of planning. | Run model review and acceptance. |
| Vibing (default) | Save the checklist and start work automatically. | Run model review and acceptance. |
| Vibe MAX | Dispatch work directly. | Record review and acceptance as skipped, including checks at merge time. |

1. **Choose a target.** The header starts on the current branch, or the first local branch on a detached HEAD. Use Ctrl+B to cycle branches or enter `/branch vibeq-demo` to select an existing branch by name. The header shows where the target is checked out. A clean target checkout receives the landing while staying on the same branch.
2. **Submit a prompt.** To set a one-time acceptance check, enter `/check test -s .vibeq-change.md`, then type your prompt and press Enter. A successful enqueue clears the prompt and check. A failed enqueue keeps both so you can retry. Enter `/check` alone to clear the override.
3. **Follow or approve the change.** Press Tab to focus the list, select a task, and press Enter for details. When manual merge approval is enabled, or for Vibe MAX, press `m` to request a childless task’s merge. For a routed parent, use Tab or Shift+Tab to cycle ready children. The footer names the child that `m` will merge. You can approve another child once its dependencies have landed.
4. **Resolve a blocker.** Open a task marked `needs input` to read the reason and evidence. A merge conflict pauses automatic delivery for review. The worker waits while the target checkout has local changes or an active Git operation. It resumes when the checkout becomes available. Work and verification run in private worktrees. Retrying the parent resumes its blocked children too. Other runnable tasks can progress while one waits for approval.

| Key | Prompt | Task list | Task detail |
| --- | --- | --- | --- |
| Enter | Submit prompt or slash command | Open selected task | |
| Tab | Complete a suggestion or focus the list | Focus prompt | Select next ready child |
| Shift+Tab | | | Select previous ready child |
| Esc | Cancel the picker or focus the list | | Return to list |
| ↑ / ↓ or k / j | | Move selection | Scroll |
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
| `approve <id>` / `revise <id> <changes>` | Approve the pending Vibes plan or request another proposal. |
| `retry <id>` | Resolve open input for the specified parent or child and resume its blocked work. |
| `schedule add [--mode mode] [--branch name] [--timezone name] [--missed skip] [--name text] <prompt>` | Store a prompt and make its first occurrence due immediately. |

A schedule keeps one active parent while that parent is queued, running, or awaiting merge. Completing an occurrence consumes its due time. A later occurrence needs a later due time. The timezone and missed-run fields are stored as metadata. The current CLI offers no interval or calendar expression.

## Configure the worker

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
| `commands.route`, `profiles[].work` | Split a prompt into deliverables and choose work commands by profile. Discovery lists installed harnesses. Configure the executable in the command array to run one. |
| `auto_merge` | Defaults to `true`. Set to `false` before submission to approve validated merges manually. Tasks submitted by an older worker retain their original approval behavior. |
| `retry_limit` | Extra automatic attempts after a phase failure. The default is one. |
| `conflict_policy`, `commands.rework` | The default `needs_input` pauses on a merge conflict. Set the policy to `rework` and supply a command to resolve the conflicted cherry-pick. |
| `remote.url`, `remote.base`, `remote.upstream` | Opt into fetching an upstream base and fast-forwarding an available target during a childless parent merge. |
| `remote.push`, `remote.pr` | With a configured URL, push the target branch or record PR metadata in SQLite. The PR option writes a local record. |

Harness commands receive `VIBEQ_PROMPT`, `VIBEQ_TASK_ID`, `VIBEQ_BRANCH`, `VIBEQ_BASE`, and `VIBEQ_COMMIT`. Child commands also receive `VIBEQ_PARENT_ID` and `VIBEQ_PROFILE`. A command can print `VIBEQ_TOKENS=N` to report token usage.

## Local state and development

Before contributing, read the [repository instructions](AGENTS.md). For custom agent harnesses, include that file in the agent's project context. The [changelog](CHANGELOG.md) records updates that matter to users and maintainers.

The project’s `.vibeq/` directory holds `config.json`, `vibeq.db`, private worktrees, the worker lock, and the worker log. Initialization adds `.vibeq/` to Git’s local exclude file. Run `go test ./...` from the source checkout to exercise the worker, Git landing, recovery, and TUI workflows.

![A submitted prompt becomes one or more reviewed candidates. Each approved change lands on the selected branch after the applicable checks pass.](docs/diagrams/overview.svg)

For routing JSON, the scope of each acceptance check, merge recovery, and diagram sources, see [How a prompt becomes a commit](docs/prompt-flow.md).
