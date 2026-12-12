# ![VibeQ](docs/art/vibeq.svg)

VibeQ helps you delegate work to several AI assistants, follow their progress and review the results in one terminal. Its board and history live in your Git project. You can use it without a hosting account.

[See the feature wish list](docs/wishlist.md) for what works today and four requests to prioritize next.

![Sample VibeQ board showing requests from several people and Grok Bot, waiting cards, and tasks ready for approval](docs/art/board.svg)

## Set up your project

1. Open `vibeq` in your project. On first launch, choose your assistants. To change your choices later, type **/setup**.
2. Choose **General work**, pick an installed assistant such as Grok, OpenCode, Claude Code, or Codex, and keep the default model and effort if you’re unsure. You’ll need the assistant installed and signed in on this computer.
3. Want Claude to handle the look of your app? Choose **Design and frontend → Claude Code**, then **Save settings**. Try **Design: Make the navigation easier to use on a phone.**

You can also choose separate assistants for planning, reviewing, and fixing a change. [Choose your assistants](docs/work-profiles.md)

After setup, try “Let people choose weekly emails in Settings.” Press **Ctrl+S** to save it for later. The empty board shows when work will start and whether changes will merge automatically. To review each change yourself, choose **/merge → manual** before creating the request.

## Manage several requests

**Have a list?** Paste it into **/batch**. Press **Ctrl+S** to preview cards, edit the suggested roles, add goals and choose which requests should wait for others. Review the final list before you confirm. Track the group in **/batches** and press **i** for its decisions. [Try a three-card example](docs/batches.md).

1. **Choose who works.** Open **/assign** for the next request. Choose a named role or **auto** to let the planner choose assistants and split the work when useful. For example, try “Let people choose weekly emails and show their saved choice on the settings page.” Choose **Vibes** first to review the plan before work starts. Skip this picker to keep your usual project routing.
2. **Start now or save for later.** Type a request. Press **Enter** to queue it or **Ctrl+S** to save it in Backlog. Press **Tab** to select a saved request, then **s** to start it. It keeps its original settings and starts from the latest version of the selected branch.
3. **Open the board.** Type **/board** to see Backlog, Ready, Working, Review and Done across all branches. Narrow terminals group the same cards vertically. Use the arrows to move and **Enter** to inspect a request. Press **b** to switch between the board and the branch list. **Tab** returns to the prompt.
4. **Find decisions.** Open **/inbox** or press **i** from the board or list. **Needs me** has an entry for each question or approval. Press **Enter** to inspect one. The footer shows how to reply, approve a specific change or review a proposed merge. Answered items leave the inbox while the assistant works. **Esc** returns to the previous view.
5. **Review the result.** Open a task and press **v** for a [quick review](#review-a-change). Press **d** to read the edits, **Tab** to switch between changes and **Esc** to return. Press **t** for a timeline of decisions, failures and merges.
6. **Track pull requests.** Press **p** in a task to add links or update a local report. Search all linked requests with **/prs**. For GitHub links, **Ctrl+G** reads the latest checks and feedback.

**Keep related work in order.** Press **Ctrl+O** while typing to select requests that should merge first. Open **/queue** to see what’s waiting. Press **o** to compare pending edits to the same files. Choose **/conflicts** to have an assistant prepare a fix for your approval. [Put requests in order and review conflicts](docs/merges.md).

**Narrow the board.** Press **f** on the board or list, or type **/filter**. To see open work from Grok Bot, choose **Open**, press **Tab** to reach **Requester**, select **Grok Bot** and press **Enter**. The counts preview what matches. Your inbox still includes decisions from the whole project.

- Combine a search with any choice of state, requester, assistant, branch or batch.
- Type words in any order or use double quotes to keep a phrase together. For example, `"weekly emails"` skips “Weekly summary of unread emails”.
- To find a card or batch by ID, paste the full ID or at least its first four characters.
- **Ctrl+R** resets your choices. **Esc** cancels the picker or clears an applied filter on the board.

A **Waiting** column means all queued requests need earlier changes. When some can start, **Ready** shows the counts. Select a waiting card to see what it needs. On a narrower screen, the same cards appear in groups with the selected request's details below.

## Change what starts next

Choose **/priority** before submitting a request or batch. **High** gets the next available slot ahead of normal and low priority work once its prerequisites are met. Requests at the same level start oldest first. Running work, review decisions and merges keep their own order.

Type **/manage** to see requests that haven't started across all branches, or press **z** on a card. Pick a request and choose **Set priority**, **Change assistant**, **Pause** or **Cancel request**.

- **Change assistant** uses the team saved with the request. Its checks, reviewers and delivery choice stay the same.
- **Pause** keeps a card out of the queue even when its batch starts. Choose **Resume** to queue it again with the latest project changes.
- **Cancel request** removes the card from the board when you confirm with **c**. Change any requests waiting on it first with **w**. **Tab** in **/manage** shows cancelled cards. Restore one to Backlog to keep working on it. Its history stays available.

## See which assistants are busy

Open **/limits** and press **Tab**. Each row shows the assistant, request, current step and how long it has been running or waiting. Press **Enter** to open the task. **Esc** brings you back.

If one assistant struggles with several requests, press **Tab** to return to the limits list. Choose that assistant, press **Enter** and use **←→** to choose **One at a time**. Press **↓** to choose a time per call, then **Enter** to save. **r** restores the default choices in the editor. All roles using that assistant share the limit in this project.

By default **/parallel** allows two tasks at once. Each assistant has ten minutes per call and no extra limit on simultaneous calls. Waiting for an assistant uses a task slot and leaves the full time available when the call starts. Raising a limit can start waiting calls. A lower limit lets running calls finish with their original time allowance.

## Review a change

Open **/inbox**, choose a change and press **v**. **Quick review** shows what changed and which steps ran. Look for **Worth checking** and **Try it**. An assistant might suggest “Select Weekly, save and open the settings again. Weekly should still be selected.” These are suggestions you can try yourself when you have the change available.

**Formatting only** checks the edits for issues such as unwanted spaces. **Placeholder** means a step was set up to do nothing. **Skipped** means the worker left a step out. **Missing** means VibeQ lacks a result for this version. A passing project check covers only what your project tests. **Reused** means the exact same version had already passed that check.

Press **d** to inspect edits or **o** for detailed output. Press **Esc** to return to the task and its current decision. The summary and edit preview cannot approve a change.

**Need a change before merging?** On a local merge waiting for approval, press **e** in the task or quick review. Describe the edit and press **Enter**. For example, “Keep daily as the default for existing customers.” The assistant revises that part privately. After review and checks, a new decision appears in **/inbox**. If the edit failed, the card identifies the previous version. Check which one you want before pressing **m**. To use this workflow, choose manual merging before submitting work.

## Find a decision and build on it

Suppose you want to know why daily emails stayed on. Press **Ctrl+F** or open **/history**, then press **Tab** until you reach **Decisions** and type “daily emails”. **Ctrl+T** opens the matching discussion for reading. A reference like **#42** can be reopened with **/discussion #42**. Use **/inbox** to act on a current question.

Use **Tab** or **Shift+Tab** in history to look for a file, person, check, branch, date or pull request. **Enter** opens the task. Press **t** for its timeline or **R** (Shift+R) to visit the original request and related follow-ups.

Press **f** in a task to ask for a follow-up on the same branch with the same delivery choice. For example, “Also let people pause daily emails on weekends.” If the first request still needs to merge, VibeQ suggests waiting for it. Press **Ctrl+O** to change that choice. Press **Enter** to queue the follow-up or **Ctrl+S** to save it for later.

## Catch up when you return

Open **/recap** or press **n** on the board. **Since I left** groups updates by request, with questions and approvals first. Press **Tab** to filter for decisions or finished work and **Enter** to open a card. Use **g** to bring in newer activity. From **All**, press **m** to mark the displayed updates as seen. This saves your place in the local project. Pending approvals stay in **/inbox**.

Want a desktop alert while the terminal is closed? Open **/notify**, select **Decisions only** or **Decisions and completions**, and press **Enter**. Press **t** on that screen to send a sample. Alerts start off. The worker groups new activity and shows counts only. Existing tasks won't trigger alerts until something changes. Use a desktop session with `notify-send` on Linux or `osascript` on macOS. If the desktop is unavailable, the worker retries and **/recap** keeps working.

## Let a bot delegate work

Type **/bots** and choose **Grok Build**, **Local assistant** or **Grok Bot**. Start with the suggested permissions so the assistant can ask for work and answer questions while you keep approval. Try “Use VibeQ to save a request for later to improve the settings page. Tell me its task number.” Find the requester on **/board** and follow the decisions in **/inbox**.

[Connect an assistant](docs/bots.md) for local use or through your own HTTPS gateway for Grok Bot. For scripts running on the project computer, see the [local delegation reference](docs/delegation.md).

## Decide when a request is done

Keep the default to merge into your project. Choose **/deliver** before submitting a request if you want to [open one or more GitHub pull requests](docs/github.md).

| Choose | When it reaches Done |
| --- | --- |
| **Local** | The change lands on the project's target branch. Your existing push settings still apply. |
| **Review** | GitHub has opened every required pull request. VibeQ keeps following the reviews. |
| **GitHub** | VibeQ confirms the required merges on GitHub and runs the checks for your chosen mode on the combined result. |

The choice applies to the next request. Each GitHub publication needs your approval in **Needs me**. Merging on GitHub is a separate decision. Independent parts can proceed while the assistant waits for a prerequisite to merge.

## Choose how carefully VibeQ works

| Mode | Before implementation | If validation fails | Local merge |
| --- | --- | --- | --- |
| **Vibes** — most careful | The harness proposes a plan using the codebase and recent task history. Read it, discuss changes, and approve it before work starts. | The worker shows what failed and proposes a repair. You can discuss it or approve it before the worker edits the candidate. The worker validates the result again. | Automatic after checks pass by default. |
| **Vibing** — default | The harness plans and starts work automatically. | The worker tries up to `retry_limit` automatic repairs per affected task or child (default **1**). If validation still fails, you get the failure and a rework plan to discuss or approve. Set the limit to **0** for immediate input. | Automatic after checks pass by default. |
| **Vibe Maxing** — most reckless | The worker accepts the plan and starts immediately. | Model review and acceptance checks are skipped, including checks on the landing commit. A broken change can land. | Automatic, even with manual merge approval selected. |

Open `/mode` in the TUI, or pass `--mode vibes`, `--mode vibing`, or `--mode vibe-maxing` to `submit`. The older `vibe-max` spelling also works. All three modes preserve local edits and respect Git delivery blockers.

## Install and update

For a first installation from source, use Git and Go 1.26.10 or later. Open the VibeQ source folder and run the following commands. Add `$HOME/.local/bin` to your shell's `PATH` if needed.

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

Open `vibeq` in your project. Closing the terminal leaves the background worker processing queued requests. Reopen VibeQ and choose **/recap** to see what happened while you were away.

The three bars in the VibeQ logo move gently while a task runs. Type `/motion` to turn the animation off or on for this session.

Type `/` to browse commands. Type `/mo` and press Tab, or enter `/mode`, to open the mode picker. The current mode is highlighted. Type to filter or use ↑/↓ to move, then press Enter to apply. Tab fills the highlighted suggestion into the prompt. Esc cancels the picker. The same controls work for `/branch`. You can also enter a full command such as `/mode vibes`. The selection applies to subsequent prompts in this TUI session.

1. **Pick a destination.** The header shows your project and branch. Keep the suggested branch or open **/branch** to choose another one.
2. **Describe the result.** Try “Keep weekly emails turned on for existing accounts.” Press **Enter** to start or **Ctrl+S** to save for later. If a request can't be saved, your draft stays in the prompt.
3. **Open the request.** Press **Tab** to move to the list, then **Enter**. Press **v** for the short review or **d** to see the edits. Press **f** to create a linked follow-up.
4. **Answer a question.** Open **/inbox**, select a decision and press **Enter**. Press **Enter** again to ask “Why is that needed?” or describe what should change. Read the proposed step and its effect before pressing **a**. A reply to a [private conflict fix](docs/merges.md) asks for a new version. Use **a** to approve the displayed fix.
5. **Approve a local merge.** With manual approval selected, open the specific **Merge** item in **Needs me**. Press **e** to request edits or **m** to approve. Look for **Merged locally** to confirm that the work reached the branch.

**Work on several prompts at once.** VibeQ starts up to **two tasks at once** by default. Each works in its own checkout. Extra tasks wait for a free slot, and a task waiting for your input frees its slot. Open `/parallel` to pick a limit, or enter a number such as `/parallel 4`. The change applies to this project immediately. Lowering the limit lets active tasks finish.

**Choose when to merge.** VibeQ merges one ready change at a time across the project while other tasks keep working. Open `/merge` and choose **auto** to merge after checks pass, or **manual** to approve each ready change with **m**. This choice applies to new Vibes and Vibing tasks. Vibe Maxing always requests a local merge automatically. All modes require separate approval for GitHub publications and merges.

**See project usage.** The main screen shows reported tokens across all tasks and branches, grouped by model. Open `/tokens` for the full breakdown. Older or custom tasks appear when they reported usage. Counts with no recorded model appear under **Unknown model**.

**Customize the phase prompts.** Type `/prompts`, choose **plan**, **work**, **validation**, or **rework**, and write instructions in your own words. For example, under **validation**, enter “Check that the form works using only the keyboard.” Press **Ctrl+S** to save for new tasks. **Ctrl+R** clears the instructions and **Esc** discards edits. VibeQ supplies the task, approved plan, and check results when each step needs them.

**Watch a task work.** Select the task and press Enter. Its latest output appears automatically and refreshes as the assistant or command writes. Press **o** to expand it, **↑** or **Page Up** to pause and read earlier lines, **Space** to follow the newest output, and **Esc** to return to the task. For tasks split into smaller jobs, each section names the job and step. You can reopen a completed task to read its recent output. Commands that buffer their own output appear when they flush it.

| Key | Prompt | List or board | Task detail |
| --- | --- | --- | --- |
| Enter | Submit prompt or slash command | Open selected task | Reply to the current question or send your message |
| Ctrl+S | Save the request for later | | |
| s | | Start a saved request | Start this saved request |
| Tab | Complete a suggestion or focus the list | Focus prompt | Select next question or ready child |
| Shift+Tab | | | Select previous question or ready child |
| Esc | Cancel the picker or focus the list | Clear filters or leave the board | Return to the previous view |
| ↑ / ↓ or k / j | | Move selection | Scroll |
| b | | Switch between board and list | |
| ← / → | | Change board column | |
| i | | Open Needs me | Jump to a decision for this request |
| n | | Catch up on changes | |
| a / e | | | Accept the proposed next step / request a revised plan or local change |
| v / d | | | Quick review / inspect edits |
| x | | | Request an updated local conflict fix |
| p / u | | | View PRs / review a publication decision |
| t | | | Open the timeline |
| o | | | Expand recent command output |
| l | | | Toggle activity |
| Shift+R | | | Visit a related request |
| m | | Request merge or open a routed parent | Request the displayed merge |
| r | | Retry selected parent | Retry the displayed step when the assistant is unavailable |
| g | | Refresh | |
| f | | Filter cards | Start a follow-up |
| z / w | | Manage a request / change its prerequisites | Same before work starts |
| F1 | Find an action without losing a draft | Find an action | Task shortcuts |
| Ctrl+F | Search project history | Search project history | |
| Ctrl+N | Turn a draft into a list | | |
| Ctrl+O | Choose requests to wait for | | |
| Shift+B | | Browse batches | Open this task’s batch |
| Ctrl+B | Cycle target | Cycle target | |
| q | | Quit TUI | Return to list |
| Ctrl+C | Quit TUI | Quit TUI | Quit TUI |

Press **F1** at the prompt or type **/help**. Search by what you want to do, such as “merge conflict” or “Grok Bot”. Use **Tab** to change topics, the arrows to choose an action and **Enter** to open it. **Esc** goes back. Open help with **?** on the board, list or inside a task. In a task, the shortcuts focus on that request. Approvals always happen outside help.

## Advanced CLI reference

Use `vibeq --repo /path/to/project <command>` to select another repository. From the source checkout, `go run ./cmd/vibeq status` also works.

| Command | Effect |
| --- | --- |
| `setup` | Choose assistants, models, and effort in a guided screen. |
| `init` | Create the project configuration and local state directories. |
| `mcp [--profile grok-build\|local]` | [Connect a trusted MCP client](docs/bots.md#advanced-reference-for-connector-authors) with a saved profile. Without options, use a separate read-only connection. |
| `queue [--json] [--batch id]` | Show estimated local merge order, PRs and prerequisites. |
| `assistants [--json]` | Show the project limit, each assistant’s running and waiting tasks, and the time limits for new calls. |
| `overlaps [--json] [task]` | Compare pending edits to the same file and destination, optionally limited to files shared with one request. |
| `after <task> <tasks...>` | Replace a saved or queued request’s prerequisites. Use `--clear` in place of the list to remove them. |
| `propose <decision> [guidance]` and `diff <decision>` | Prepare or [compare a local conflict fix](docs/merges.md). |
| `submit [--priority high\|normal\|low] [--mode mode] [--branch name] [--check cmd] [--assign auto\|profile] [--deliver local\|review\|github] [--backlog] [--after task] [--follow-up task] [--from name] [--request-id key] <prompt>` | Save a request and print its stable task ID. |
| `batch [--preview] [--ordered] [--backlog] [--json] <requests...>` | [Preview or save a list](docs/batches.md#advanced-cli-reference). Use `--stdin` to read a list instead. |
| `batches [--json] [batch-id]` | Find a group or see its totals and each card in the order submitted. |
| `start-batch <batch>` | Start the remaining saved cards in a group. |
| `manage <task> pause\|resume\|cancel\|restore` | Change the state of a request before it starts. |
| `manage <task> priority <level>` or `manage <task> assign <role>` | Set priority or choose a saved role, `project` or `auto` before work starts. |
| `start <task>` | Start a saved backlog request. |
| `inbox [--json] [--batch id]` | List actionable questions and merge approvals across the project. |
| `recap [--json] [--after cursor \| --mark-seen cursor]` | Read updated requests or mark the exact displayed window seen. The CLI and TUI share a reading position in the local project. Use `--after 0` to revisit all recorded activity. |
| `show [--json] [--wait 30s] <task>` | Get a task summary, optionally waiting for a decision or completion. |
| `reply <decision> <message>` / `accept <decision>` | Reply to the current question or accept a specific proposal or merge. |
| `history [--json] [words]` / `discussion <number>` | [Search project history](docs/delegation.md#find-previous-work-and-track-existing-reviews) or read a discussion from its timeline number. |
| `events [--json] [--from name] [--after cursor] [--limit count] [--wait 30s] [task]` | Read activity in order and [resume across reconnects](docs/delegation.md#resume-after-a-disconnection). |
| `pr <task> <url> [state]` | Save or update a pull request link locally. |
| `pr sync [task [url]]` | Read GitHub checks, review status and recent feedback. |
| `publish <decision>` / `verify <decision>` | Publish the displayed PR revision or retry verification of a merge. See the [GitHub command reference](docs/github.md#advanced-command-reference) for revisions, outside edits and merges. |
| `worker [--once]` | Run the queue. With `--once`, process currently runnable work and exit. One worker holds the lock per project. |
| `status [--json]` | List parent IDs, states, branches, and prompts. JSON includes child IDs, phase evidence, input requests, and merge attempts. |
| `merge <id>` | Request the merge of a ready childless parent or an individual ready child. |
| `approve <id>` / `revise <id> <changes>` | Approve the initial or repair plan, or discuss changes. Use the child ID for a specific child’s repair. |
| `retry <id>` | Resolve open input for the specified parent or child and resume its blocked work. |
| `schedule add [--mode mode] [--branch name] [--timezone name] [--missed skip] [--name text] <prompt>` | Store a prompt and make its first occurrence due immediately. |

A schedule keeps one active parent while that parent is queued, running, or awaiting merge. Completing an occurrence consumes its due time. A later occurrence needs a later due time. The timezone and missed-run fields are stored as metadata. The current CLI offers no interval or calendar expression.

## Advanced project settings

Most people can use **/setup** for all assistant preferences. Projects with custom routing or test scripts can also use the [advanced command reference](docs/custom-commands.md).

For a single request, use **/check** with a trusted command that already works in this project. For example, in a Go project, enter `/check go test ./...` before describing the change. The check runs in the project’s working copy for that task. A successful submission clears it. If submission fails, the draft and check stay together. Use `/check` alone to clear the override. A [goal in a batch](docs/batches.md) gives an assistant instructions without running a command.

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
