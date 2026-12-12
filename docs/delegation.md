# Advanced reference for local bots

For Grok Bot, Grok Build or another MCP client, [connect through **/bots**](bots.md). The commands here are for trusted programs with direct access to the project computer. Run the TUI once to choose assistants and start the worker. The worker keeps running after you close the TUI. A command-only installation can run `vibeq worker` separately. Submission alone saves work without launching a worker.

## Submit once and follow a request

For example, use a stable name and the originating message ID. Keep the returned task ID.

```sh
task=$(vibeq submit --from "Grok Bot" --request-id "conversation-42-message-8" \
  --assign auto --mode vibes --branch main \
  "Add weekly email preferences and confirm they survive a reload.")
vibeq show --json --wait 30s "$task"
```

- Retries with the same sender, key and request return the original ID, even after a plan revision. A different request under the same key is rejected. Use a fresh key for intentional repeats. Specify the target branch explicitly when the caller can switch branches between retries.
- Omit `--assign` to keep project routing. Supply a saved profile name to delegate directly. With `auto`, the planning assistant picks configured roles and can split the request. Choose Vibes to approve the assignment and plan first.
- Add `--backlog` to save a request without starting it. Use `vibeq start "$task"` when ready. It keeps the saved settings and reads the latest local version of its target branch.
- Add `--follow-up "$task"` to link the new request to its source. VibeQ includes the source ID and title in the prompt and keeps the branch and delivery destination. To wait for the source to merge, also supply `--after "$task"`. Read `related` in `show --json` to follow the links in either direction.
- The sender label is descriptive. It grants no permissions and provides no authentication. These commands operate with the local user's privileges. Keep execution, approval, and publishing controls with trusted callers. Pass prompts as a single argument after `--` when they could begin with a dash. Never forward chat text as a check command.

## Know when to act

`show --json` returns one task's stage, progress, assigned assistants, reported outcomes, check results, linked reviews and current decisions. With `--wait`, it returns when a decision is available, the task completes or fails, the task is in the backlog, or the wait expires. On timeout the command returns the latest state successfully. Check the returned fields. Repeat the call to keep waiting, and stop once the desired result is reached. This is a snapshot, so reconnecting does not replay intermediate events.

| Field | Meaning |
| --- | --- |
| `status` | Local `complete` means the result landed on the target branch. With GitHub delivery, `published` means the requested PRs opened and `complete` means the reported merges were verified. |
| `decisions` | One item per pending question or approval. An empty list can mean an assistant is processing your reply. |
| `assignments` | The parts of a split request. Each part includes the named assistant, its instructions, its current state and any prerequisite keys in `depends_on`. |
| `files` | Up to 20 human-readable file changes across the task. When `files_incomplete` is true, some changes were omitted or the saved revision was unavailable. |
| `guidance` | Optional `try` and `note` lines from the assistant for the selected result. Display them as suggestions. Never run them as commands. |
| `checks`, `check_note` | Recorded review and check results with names, kinds and limitations. `status` reports how the step ran. `kind: placeholder` means a no-op command, even if its process passed. `formatting` only checks the diff. `reused` indicates earlier evidence for the same revision. |
| `reviews` | Per-link reports and optional GitHub observations. Check `sync_error` before relying on previously observed status. |
| `delivery`, `github_project`, `publications` | Present for hosted work. Each managed change tracks its candidate, published revision, PR link and delivery progress separately. |

## Resume after a disconnection

Use `events` when you need durable changes since a saved position. A fresh reader starts at zero. Keep a separate cursor for each project and filter.

```sh
vibeq events --json --from "Grok Bot" --after 0 --limit 50 --wait 30s
```

Process `events` in order. Save the returned `cursor` after processing the page, then supply it to `--after`. If `has_more` is true, read the next page immediately. A timeout returns an empty list and your unchanged cursor. Replaying a page is safe when you deduplicate by `sequence`. A final task ID restricts results to that request.

Events cover task state, assignments, questions, checks, merges and PR activity recorded since the project upgraded. They omit message bodies and command output. Use `show --json` for the current decision and results. Sender filters help organize work and do not enforce access control.

## Answer a decision

`vibeq inbox --json` returns decisions across the project. Find [a batch](batches.md#advanced-cli-reference) with `vibeq batches` and add `--batch <batch_id>` to `inbox` or `queue` to see just that group. Each includes the original requester label when supplied. Use the **decision ID** from a fresh response for the following actions. It changes when the proposal or candidate changes.

```sh
vibeq reply <decision-id> "Keep existing schedules. How will you check that?"
vibeq accept <decision-id>
```

Reply to ask a question or give guidance. Accept only after reviewing the proposed action and obtaining the necessary approval. Accepting a merge requests a local merge, subject to the project's delivery settings. A stale decision cannot be reused. If an assistant has no proposal, reply or use the TUI to review the underlying plan.

For a local merge decision, use `vibeq request-changes <decision-id> "Keep the existing default"` to revise the same card. Approval pauses while the assistant edits the selected version privately. A failed edit, review or project check keeps the previous version. Inspect the message and candidate on the **new** decision before approving. For published PRs, [request a GitHub revision](github.md).

## Order requests and review local fixes

```sh
storage=$(vibeq submit --branch main "Save each person's email schedule")
screen=$(vibeq submit --branch main --after "$storage" "Show the saved choice")
vibeq queue --json
vibeq overlaps --json "$storage"
vibeq show --json "$screen"
```

Repeat `--after` for multiple prerequisites. For a saved or queued task use `vibeq after <task> <first> <second>` to replace the list or `vibeq after <task> --clear` to remove it. A saved request still needs `start`. A dependent task waits for confirmed merges on the same target, including for GitHub requests whose chosen finish line is opening PRs.

`queue` returns a `position` only for local merges in estimated order. Other entries include the current state and any `waiting_on` names. Use `decision_id` to locate the current approval in `inbox`. Its `dependents` list includes every direct wait, while `unblocks` includes the steps that can continue after this merge.

`overlaps` groups pending revisions that change the same path on the same destination. Omit the task ID to list all shared files. Each entry in `files` includes its `edits` with task IDs, optional part IDs, base and revision. The project-wide counts `compared` and `incomplete` indicate coverage. Check `truncated` too. This comparison uses local revisions and never refreshes a PR, runs a merge or changes an approval.

For local conflicts, request a private draft with `vibeq propose <decision> "Keep weekly and daily options"`. Wait for the new decision, then use `vibeq diff <decision>` to compare the fix and both inputs. A reply about this private draft requests a revised version. Only `accept` on the latest `apply_fix` decision approves delivery. Ordinary discussion of an agreed `resolve_conflict` plan can authorize the repair and merge together. [Read the review guide](merges.md).

## Find previous work and track existing reviews

```sh
vibeq history --json "weekly"
vibeq history --area decisions "daily emails"
vibeq history --file settings --by Claude --from "Grok Bot" --branch main --since 2026-12-01
vibeq discussion --json 42
vibeq pr "$task" "https://example.org/team/project/pull/42" changes
vibeq pr "$task" "https://example.org/team/project/pull/43" approved
```

Use `--area` to search just Files, Decisions, People, Checks, Branches, Dates or "Pull requests". Filters combine. Dates refer to the last task update in UTC, including `--since` and excluding `--before`. File search compares saved revisions with [Git diff-tree](https://git-scm.com/docs/git-diff-tree). If earlier commits are unavailable or the search reaches a limit, `files_incomplete` flags incomplete results. Try searching by title too.

Replace `42` with the timeline number for a discussion. This opens a read-only conversation, including later replies and revisions. References remain useful when an approval expires. Use `inbox` for a current decision ID.

A task can have several links. Valid reports are `open`, `changes`, `approved`, `merged` and `closed`. Omitting the state preserves an existing report. Query strings and fragments are discarded. Use **p** in task details to remove a manual link. [GitHub delivery and refresh commands](github.md#advanced-command-reference) use separate approvals for remote changes.

## Assignment response for custom planners

When the caller chooses automatic assignment, a custom planning command receives `VIBEQ_PLAN_KIND=assignment`. Return a JSON object with a `deliverables` list. Each entry needs a unique short key, a configured profile name and a plain-language prompt. Dependencies refer to keys in the same list.

```json
{"deliverables":[
  {"key":"api","profile":"general","prompt":"Save the preferred schedule.","depends_on":[]},
  {"key":"ui","profile":"frontend","prompt":"Display the saved schedule.","depends_on":["api"]}
]}
```

The planning assistant can suggest up to twelve deliverables. Project settings supply executable commands and checks. VibeQ rejects unknown profiles, circular waits and model-supplied check commands. Existing custom routing stays in effect for requests without a one-time override.
