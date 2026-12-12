# How a prompt becomes a commit

The worker tracks two Git revisions at different times. The **base** captures where work starts. The **expected tip** captures where the worker intends to land the approved change. If another task lands in between, vibeQ prepares a landing on the newer tip and checks that result before moving the branch.

![A prompt is snapshotted, routed as one parent or several subtasks, reviewed, and merged onto the target branch by compare-and-swap.](diagrams/overview.svg)

Source: [`diagrams/overview.d2`](diagrams/overview.d2).

## Submit

Submission checks that the branch exists and reads `refs/heads/<branch>`. For immediate work the worker saves these fields on the parent.

- status `queued`
- the selected mode, defaulting to `vibing`
- the prompt, the target branch, and the base commit
- a JSON snapshot of the config and the separate acceptance override from `--check` or `/check` when you set one

Choosing **Ctrl+S** or `submit --backlog` creates a saved request with status `backlog`. The worker leaves it alone until you press **s** or use `vibeq start`. Starting keeps the saved settings and refreshes the base from the selected local branch.

The CLI prints the task id. The TUI flashes `queued <id>`. The parent is childless at this moment. Routing, which may add subtasks, happens on the worker.

The worker runs up to two independent prompts concurrently by default. Open `/parallel` to change the project's work limit while the worker runs. Lowering it allows existing work to finish before admitting more. A parent and its subtasks share one slot, and a task waiting for a person or a merge frees its work slot. A separate slot handles one merge at a time for the entire project.

Use [**/limits**](../README.md#see-which-assistants-are-busy) for a limit shared by all roles using the same program in this project. This covers planning, automatic assignment, discussions, work, review, revisions and repairs. A waiting call holds its task or merge slot. Calls start in the order they reach that assistant. A review that runs out of time pauses for another review. It does not authorize a change to the candidate.

VibeQ groups common script interpreters under **Custom commands**. Limits apply to the program VibeQ starts. A script can launch other tools that VibeQ cannot count individually. Project acceptance checks and custom routing commands keep their own ten-minute timeout. Current calls are recorded locally until they finish. Restarting the worker clears leftover activity records after an interruption.

Vibes pauses after routing so you can review the proposed work in task details or CLI status. Approval releases work. A revision adds your feedback to the prompt and routes a new proposal. The Vibes and Vibing routers receive recent task summaries for the target branch in `VIBEQ_TASK_CONTEXT`. All planners receive recent branch history and operate in a private checkout. An accepted plan reaches work through `VIBEQ_PLAN` and `VIBEQ_PROMPT`. Vibing accepts the plan automatically and saves a checklist. Vibe Maxing also accepts its plan automatically, requests the merge itself, and records verification as skipped on the candidate and landing, including the final parent check.

A schedule uses the same insert and preserves its selected mode. `schedule add` stores `next_run` as the current time, so the row is due immediately. Timezone and missed-run are stored on the row. The worker starts at most one occurrence while the schedule's active parent is `queued`, `running`, or `merge pending`. After completion the worker waits for a later due time.

## Wait for earlier requests

`submit --after` and the [Start after picker](merges.md) save task IDs in `task_dependencies`. The worker waits for all prerequisites to reach `complete` on the same project and branch. It verifies their delivered revisions against the current target before planning. The local merge path repeats the ancestry check before preparing delivery. A GitHub PR that is open for review can satisfy its owner's finish line while dependent work waits for a verified merge.

A saved task still requires an explicit start. A queued task can change its prerequisites until the worker claims it. The claim checks the task version and the current prerequisite states in the same update. Circular waits and incompatible targets roll back the edit.

## One deliverable

When routing produces zero or one deliverable, the parent stays childless. It owns the candidate, the phases, and the merge attempt.

![Sequence from submit through work, review, acceptance, a merge, and one delivery transaction.](diagrams/childless-sequence.svg)

Source: [`diagrams/childless-sequence.d2`](diagrams/childless-sequence.d2).

The worktree is `.vibeq/worktrees/work-<id>`, detached at the snapshotted base. The work command runs there with `VIBEQ_PROMPT`, `VIBEQ_TASK_ID`, `VIBEQ_BRANCH`, `VIBEQ_BASE`, and `VIBEQ_COMMIT`. A dirty tree is committed. A clean tree that is still the base fails the work phase with `harness made no changes`.

Model review is `commands.review` in that worktree, recorded as phase `model_review`. If review leaves the worktree dirty, validation fails with the summary `model review changed the worktree`. Vibes asks you to approve or discuss a repair plan. Vibing applies repairs automatically up to `retry_limit` before asking for guidance. Acceptance is `commands.acceptance`, or the `--check` command stored on the task. A passing result is reused only when the commit id and the criteria hash both match.

The candidate is the final worktree commit. A harness can create several commits from the recorded base. The landing commit is a separate step, taken when the merge is dispatched.

### Harness environment

| Variable | Value passed to the command |
| --- | --- |
| `VIBEQ_PROMPT`, `VIBEQ_TASK_ID` | Prompt and ID of the parent or child whose command is running. |
| `VIBEQ_MODE` | Mode recorded on the parent. |
| `VIBEQ_BRANCH` | Selected local target branch. |
| `VIBEQ_BASE` | Recorded starting commit for that parent or child. |
| `VIBEQ_CONFLICT_FIX` | Set to `1` when preparing a private conflict proposal. Return a one-line `VIBEQ_SUMMARY=` explaining what the fix preserves. |
| `VIBEQ_CONFLICT_PREVIOUS` | Set to `1` when rerunning an earlier request's acceptance check on a combined result. |
| `VIBEQ_CONFLICT_REVIEW` | Set to `1` during review of a repaired conflict. For this turn, `VIBEQ_BASE` is the latest target and `VIBEQ_COMMIT` is the proposed repair. |
| `VIBEQ_COMMIT` | Commit supplied for the phase, such as the reviewed candidate or the landing under test. |
| `VIBEQ_PARENT_ID`, `VIBEQ_PROFILE` | Owning parent and assigned profile for child commands. The full parent prompt, including plan revisions, is available as `VIBEQ_PARENT_PROMPT`. |

## Routing

![Routing either marks a childless parent or saves subtasks once, and later ticks read those rows.](diagrams/routing.svg)

Source: [`diagrams/routing.d2`](diagrams/routing.d2).

A one-time assignment takes precedence over project routing. A named role keeps the request together. With **auto**, the planner selects configured roles and may split the work. VibeQ validates the dependency order before saving a split. See the [custom planner response](delegation.md#assignment-response-for-custom-planners).

Without an override, a design request can select the configured frontend assistant. Other requests use the project router when configured and the default profile otherwise.

The route command runs in the project directory with the parent prompt and recorded base. Print one JSON object. For example, this route makes the UI wait for the API to land.

```json
{
  "deliverables": [
    {"key": "api", "profile": "api", "prompt": "save the preference", "check": "test -s api.txt", "depends_on": []},
    {"key": "ui", "profile": "ui", "prompt": "show the preference", "check": "test -s ui.txt", "depends_on": ["api"]}
  ],
  "parent_check": "test -s api.txt && test -s ui.txt"
}
```

Each deliverable needs a `key` and a `prompt`. `profile` selects an entry in `profiles` (or the top-level `profile` when the name matches). An unknown profile name is stored with harness `command`. `check` becomes that subtask's acceptance command (`sh -c`). `depends_on` lists keys that must land on the target first. `parent_check` is the command run on the landing of the last required subtask.

Zero or one deliverable stays a childless parent. One deliverable may store its profile name on the parent. Vibes and Vibing include its instructions, deliverable check, and parent check in the plan. Approval by the user or by the mode binds them to the childless task. For both a childless task and a subtask, the assigned profile’s work command overrides the project work command when present.

Two or more deliverables are inserted in one transaction: subtask rows, dependencies, and the parent check. The parent is marked routed in that same transaction. A later tick reads those rows. Routing does not run again, including after the worker is interrupted once the rows exist.

## Several deliverables

![A subtask starts from the target tip after its dependencies have landed, then lands on its own merge.](diagrams/subtasks.svg)

Source: [`diagrams/subtasks.d2`](diagrams/subtasks.d2).

A dependency is satisfied when the earlier subtask has status `complete`, which means its landing commit is on the target. The dependent worktree `work-<subtask id>` is created from the target tip at that moment, and that tip is stored as the subtask's base.

For each child, the worker runs the selected profile's work command, falling back to `commands.work`. Review uses `commands.review`. The child enters `merge_pending` when review and acceptance pass for its current candidate. While a dependency or approval is pending, the worker can pick another parent with runnable work.

**Manual merge approval.** Validated children land automatically by default. For Vibes or Vibing tasks submitted after choosing `/merge manual`, approve one deliverable at a time. In the TUI, open the parent, use Tab or Shift+Tab to select a ready child, then press `m` to request the merge named in the footer. From the CLI, find the child ID in `vibeq status --json` and run `vibeq merge <subtask-id>`. The detail view counts how many children have landed. If the final child is blocked, earlier deliveries remain on the branch.

### Which checks run?

| Check | Commit and command context | What a failure does |
| --- | --- | --- |
| Child acceptance | The deliverable's `check`, falling back to `commands.acceptance`, verifies the candidate and its proposed landing with the child prompt and ID. | The worker retries within the phase budget, then opens an input request for the child. |
| Router's `parent_check` | On the last required child's landing, verify the combined change with that child's environment. | A failed check can name a deliverable to repair. |
| User's `--check` or `/check` | On that same combined landing, after any router check passes, run the submitted command with the **parent** prompt and ID. | The worker reports `submitted acceptance check failed` and holds the final merge for input. |

Passing evidence can be reused for the same phase, commit, and criteria hash. On a childless task the submitted check overrides the configured acceptance command for the candidate and its landing. For an older routed task whose snapshot stores only an effective `sh -c` acceptance command, the worker retains that shell check on the combined landing.

### Correct a failed router check

Vibes asks for guidance as soon as a router check fails. Vibing can use a failing `parent_check`’s `VIBEQ_FIX=<key>` output to repair a previously landed child. When the key identifies a completed child and a corrective attempt is available, VibeQ holds the unmerged child and creates a required corrective with the original profile, harness, and check. It reuses an unfinished corrective for the same key.

When the failing check names the current child, omits a key, or names an unavailable child, the worker plans a repair for the affected candidate. After Vibing exhausts its budget, the next rework plan waits for your approval.

The parent becomes `complete` after every required child has landed and the applicable final checks have passed. A held subtask is released, and its merge is requested again, once every corrective is complete.

Validation failures in Vibes open a repair proposal immediately. Vibing can plan, execute, and validate repairs automatically up to its configured limit. In task details, approve or discuss the pending proposal. An approved repair updates the affected candidate and runs it through verification and landing again. A generic retry cannot approve a plan.

A child that needs input sets the parent's needs-input flag, so `status` shows the parent id as `needs input`. Another child that is still runnable keeps running. `vibeq retry <parent id>` clears the open requests and resumes each child that was waiting: `merge pending` children are asked to merge again, and the others return to `running`.

## When a task asks for input

An open input request starts a conversation with the task’s planning assistant. It receives the task, affected deliverable, approved plan, blocker evidence, available actions, and earlier turns for that question. The worker saves each turn in the project database. The TUI shows the current question first and keeps technical evidence under **l**. If the assistant is unavailable, VibeQ saves the pending discussion and shows the available manual controls.

A question or a preference keeps the task paused. An explicit acceptance of the displayed proposal, by message or the **a** key, records the decision and schedules the corresponding step together. A revised scope can return to planning. An agreed repair carries its instructions into rework and validation. A conflict decision applies to the candidate and target revision discussed and runs in a private checkout before delivery. A busy checkout still resumes automatically when it clears. Answers are scoped to one request, including when several children need guidance.

## Landing

The worker merges automatically by default. With manual merge approval enabled for Vibes or Vibing, use the CLI or press `m` to request delivery.

![The branch queue, checkout check, conflict policy, and compare-and-swap that land one commit.](diagrams/landing.svg)

Source: [`diagrams/landing.d2`](diagrams/landing.d2).

The chart is the parent merge. A subtask merge uses the same checkout check, cherry-pick, conflict policy, acceptance command, and compare-and-swap. The upstream fast-forward runs on the parent merge only.

The worker picks one eligible parent or child merge at a time across all target branches. It also records a lock on the target branch from preparation through the ref update, including acceptance. This lets a restarted worker recover an unfinished delivery. A rebuild loops in that same pass. After six attempts the task needs input with the summary `target branch kept moving`.

**Upstream.** When the task snapshot has `remote.upstream`, a non-empty `remote.url`, and `remote.base`, the worker fetches `refs/heads/<base>` into `refs/remotes/vibeq/<base>`. If the remote commit is a strict descendant of the local tip, the worker checks whether the target is checked out before attempting the fast-forward with compare-and-swap. Equal tips and diverged histories leave the branch where it is. If that fast-forward changes the tip out from under an open merge attempt, the attempt is marked for rebuild and a new landing is prepared on the new tip.

**Attached checkouts.** A single clean target checkout advances in place. Local edits, an active Git operation, or multiple checkouts of the same target keep delivery pending. The worker rechecks these blockers and resumes automatically, including requests persisted by older versions.

**Prepare.** The worker represents the full change from the recorded base to the reviewed tree as one commit. A candidate with a single parent equal to the recorded base already has this form. When the target advances, the worker cherry-picks the full change onto the expected tip in `.vibeq/worktrees/merge-<id>`. Acceptance evidence records the resulting landing commit.

**Conflicts.** Only files Git reports as unmerged can initiate conflict repair. When the branch already includes an edit, the worker checks the existing result without adding an empty commit. The default `needs_input` starts a discussion. Accepting a `resolve_conflict` plan authorizes a private repair followed by delivery. Existing `rework` configurations can request automatic repairs for manual delivery and Vibe Maxing.

**Private proposals.** The `propose` policy or an explicit `vibeq propose` requests one isolated draft. VibeQ uses the configured repair command or the assigned work assistant and supplies the current request, earlier overlapping requests it could identify and the latest guidance. A failed attempt goes back to the decision. A reply about this draft requests another version. Accepting `apply_fix` binds the approval to the candidate, target and specific repaired revision. A changed target or revision requires a fresh decision. See [Review conflicts](merges.md).

**Review after a conflict.** VibeQ checks for new conflict markers and verifies that the repair has exactly the expected parent. In Vibes and Vibing, a reviewer inspects the repair in a separate checkout. Project checks include saved acceptance checks from earlier overlapping requests when those can be identified. Private proposals record `conflict_review`, `conflict_check`, `conflict_previous` and, for the final part, applicable `conflict_parent` and `conflict_submitted` checks. Vibe Maxing skips reviews and project checks. Reviewers must leave the checkout clean. Checks can create untracked output but must preserve the tested revision and tracked files.

**Acceptance on the landing.** The original model review stays bound to the reviewed candidate. If the landing has the same commit ID and acceptance criterion as a passing candidate, the worker records the reused evidence. A different landing commit runs the acceptance command again.

**Compare-and-swap.** The worker persists the expected tip and landing commit in an open merge attempt. It checks again for a checkout before the final ref update. A local Git push using an explicit lease and the receiver’s `updateInstead` behavior moves `refs/heads/<branch>` to the landing only if it still points at the expected tip. A rejected update is marked for rebuild before the queue is released, and the next loop prepares a landing whose first parent is the new tip.

**Record.** After the ref moves, one SQLite transaction records the delivery and completes the task (or the subtask). The worktree `work-<id>` and the merge worktree `merge-<id>` are removed. For a parent, completion means the landing is on the branch. For a subtask, the parent completes only when no required subtask remains and the parent check, if any, has passed.

## After the commit is on the branch

This section covers the default local workflow. Choosing [GitHub delivery](github.md) for a request uses a separate branch and approval for each pull request. That workflow skips the shared target push described here.

`publishDelivery` reads the task's config snapshot.

When `remote.url` is empty, it returns. When `remote.push` is set, the worker pushes `refs/heads/<branch>` to the same name on that remote. A failed push is logged and stops there, so no pull request is recorded.

When `remote.pr` is set and the parent status is `complete`, vibeQ inserts a `pull_requests` row: the remote URL, the base branch (`remote.base`, or the target branch when base is empty), the head branch (the target branch), and the landing commit. This is the tool's record of that publication. Intermediate subtask landings may push and skip the pull-request row until the parent is complete.

## Restart

On startup the worker reconciles before it dispatches.

Running phases are marked interrupted. Branch queues with no open merge attempt are released. Each open merge attempt is compared with the branch tip:

- If the landing commit is an ancestor of the tip, delivery is finalized once and the tip stays where it is.
- If the tip still equals the expected commit, the worker rearms the merge and rechecks the landing. For a parent from the older schema, it rebuilds the undelivered attempt first so all harness commits are included.
- If the tip is neither, the attempt is marked ambiguous and the task needs input with `target branch moved and delivery is ambiguous`. The branch stays where it is.

That covers a stop in the window after the ref update and before the SQLite transaction: the landing is already on the branch, so restart records it once. A stop before the ref update leaves an attempt that can resume through the normal checkout and acceptance checks.

`.vibeq/fault` holds one token for tests that need to stop in those windows. The three stop tokens make the worker exit with code 75. The tip-movement token exercises a rebuild within the same run.

| Token | Effect |
|---|---|
| `after_route` | After the routing transaction, before a harness starts |
| `before_ref_update` | After the merge-attempt row, before `update-ref` |
| `after_ref_update` | After the branch update, before the delivery transaction |
| `move_tip_before_cas` | Moves the tip once, so compare-and-swap fails and the landing is rebuilt |

## Regenerate the charts

From the repository root, use D2 v0.7.1 to rebuild the SVGs.

```bash
d2 --theme 0 docs/diagrams/overview.d2 docs/diagrams/overview.svg
d2 --theme 0 docs/diagrams/childless-sequence.d2 docs/diagrams/childless-sequence.svg
d2 --theme 0 docs/diagrams/routing.d2 docs/diagrams/routing.svg
d2 --theme 0 docs/diagrams/subtasks.d2 docs/diagrams/subtasks.svg
d2 --theme 0 docs/diagrams/landing.d2 docs/diagrams/landing.svg
```
