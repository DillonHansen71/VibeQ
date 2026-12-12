# VibeQ feature wish list

**The goal** is to hand a project ten requests, close the terminal, and come back to a short list of decisions. A person or a bot should be able to ask what changed, who did it, what passed, and where the work landed.

The [current workflow](../README.md#manage-several-requests) covers the board, backlog, decision inbox, assignment, history and optional GitHub delivery. Checked items are available to try. Unchecked items describe the remaining work. The board, conversations, local reviews, merge queue and history work without a GitLab instance or a hosting account.

## What to ask for next

I’d start with the first request. A reviewer can see that formatting passed today and still have to figure out whether the feature works. That uncertainty matters even more when two assistants have resolved a conflict.

| Priority | Request to give an assistant | How to tell it works |
| --- | --- | --- |
| 1 | “Show me how you checked each result I asked for.” | Ask for an email choice to survive a reload. Quick review shows the check that exercised the reload, its result and the version tested. If only formatting ran, the goal says **Still needs verification**. |
| 2 | “Tell me in the conversation where I asked when work needs me or finishes.” | Disconnect during a batch, then reconnect. Get one catch-up message for that conversation with a count, the most urgent question and a way to open it. A retry produces no duplicate and another conversation sees nothing. |
| 3 | “Let a different assistant pick up a stalled request.” | Switch assistants after a failed check. The replacement starts from the last saved work, sees the agreed plan and reruns the failed check. The first assistant can no longer publish its draft. Both attempts stay in history. |
| 4 | “Let me review related pull requests together.” | Open changes for saving and displaying a preference before either merges. Change the saving behavior. Only the affected reviews reopen, approvals on older versions expire and an independent help update can still merge. |

Today, a [batch goal](batches.md) gives the assistant instructions. A [connected bot](bots.md) can ask for updates, [reassignment](../README.md#change-what-starts-next) is available before work starts and [dependent PRs](github.md) wait for a verified merge.

## What a good day could look like

> Grok Bot asks, “Let people choose between daily and weekly emails. Show me that the choice survives a reload.”

In this example VibeQ returns **Weekly email** with a task ID. It suggests Codex for saving the preference and Claude Code for the settings screen. You see why the screen needs the saved preference first. Another agent can work on an unrelated export fix while you decide.

A second request has changed the same setting. VibeQ asks, **“Should existing users keep their saved schedule? The new default would otherwise switch them to weekly.”** You choose **Keep saved schedules**. The agent tests both existing and new accounts. Grok Bot receives one summary with the results and a way to reopen the request. A month later, searching for “weekly” brings up your decision and the tests that protected it.

## First, make a busy project easy to manage

- [x] **Needs me.** Gather questions, failed checks, conflicts and approvals across branches. Show the assistant’s proposal when it has one, the effect of accepting it and which steps can start after a merge. Jump straight to the affected part. Answer it, then advance to the next decision. Keep the card in its original stage.
- [x] **Board and list views.** Give each request one card with a short title, requester, assigned assistant, current step and next action. Expand the card to see its parts and what each is waiting for. Switch between **Backlog → Ready → Working → Review → Done** and a compact list without losing your place. Moving a card to Ready can start work. Mark it Done only when VibeQ confirms the requested outcome.
- [x] **[Plain-language delegation](batches.md).** Paste a list into **/batch**, check suggested roles, add success criteria and choose the order before starting. Inspect the group later in **/batches**. Filter decisions and the merge queue to that group. Let a returning bot find its outstanding cards and count remaining decisions.
- [x] **[A return path for bots](bots.md).** A connected assistant can submit a request, get a stable task number, follow it, answer permitted questions and retrieve a final summary. Repeating the same submission after a timeout returns the same number. Reconnecting catches up on missed events. Show who asked, who worked and who approved. Let owners grant submission, approval and publishing separately.
- [x] **[Catch up when I return](../README.md#catch-up-when-you-return).** Open **Since I left** to see changes by request. Choose **Decisions only** or **Decisions and completions** for grouped desktop alerts while the terminal is closed. Open a decision directly from the recap.
- [ ] **More notification choices.** Add a scheduled recap, links from desktop alerts to the exact question and optional replies to the original bot conversation.
- [x] **[A quick review](../README.md#review-a-change).** Press **v** to read what changed, what ran and any suggestions for trying it. Label failed, skipped, missing, formatting and placeholder checks. Press **d** for changes or **e** to request a revision before a local merge. Return to the decision for approval.
- [ ] **Verify each goal.** Offer named project checks alongside the result a person described. Connect each check to a specific goal and version. When no check covers a goal, suggest a short manual test and let the reviewer record the outcome.
- [x] **[Project history](../README.md#find-a-decision-and-build-on-it).** Search by words, file, assistant, requester, date or pull request. Connect the original request to decisions, retries, changes and follow-ups. Give a trusted bot **Read past discussions** to find its earlier decisions and cite a discussion number.

## Next, make several changes work together

- [x] **[Local reviews and a visible merge queue](merges.md).** Let a request contain one or several reviewable changes without publishing anything. Show the proposed order, dependencies and which change is holding up the others. Recheck each combined result against the latest project. Let unrelated ready work pass a blocked change.
- [x] **[An assistant for local merge conflicts](merges.md).** Offer **Ask me** or **Propose a fix**. Give the assistant the conflicting edits, current request and earlier requests VibeQ can identify. Have it try a fix in isolation, explain what it kept from each side and rerun available checks in Vibes and Vibing. Ask a person when the outcomes disagree, evidence is missing or the attempt limit is reached. Recheck if either side changes. Never treat a clean merge alone as proof that both features still work.
- [x] **Multiple GitHub pull requests.** Publish separate branches, read checks and feedback, ask for a specific revision and review outside edits. Dependent work starts from the verified merge of its prerequisite. Independent work can proceed. A failed publication can resume on the same PR.
- [x] **A clear finish line.** Choose local delivery, opening PRs or verified GitHub merges up front. Approve each publication or merge separately and see which step failed.
- [ ] **Stacked reviews.** Let a dependent PR open while its prerequisite is still under review. When the first changes, refresh the dependent PR and ask for fresh approval. Keep the current wait-for-merge behavior as the simpler default.

## Then, give people more control at scale

- [x] **[Catch overlaps in a batch](batches.md).** Warn about repeats and shared wording. Let people combine requests, keep them separate or order related work.
- [x] **[Spot overlaps across groups](merges.md#compare-edits-before-you-merge).** Suggest related open requests from their wording. Let one card wait for an existing request. Compare saved edits to each shared file before approving a merge.
- [x] **[Control the queue](../README.md#change-what-starts-next).** Pause, prioritize, reassign or cancel requests before work starts. Restore a cancelled request with its original history.
- [ ] **Hand off unfinished work.** Pause or reassign a request already in progress at a safe stopping point. A replacement assistant gets the agreed plan, edits, failed checks and next step. Preserve work already merged and offer a separate reviewed reversal if needed.
- [x] **[Set limits for each assistant](../README.md#see-which-assistants-are-busy).** Choose how many calls can run at once and how long each gets. See active calls and waiting requests. Open a task directly from that list.
- [ ] **Reserve capacity for urgent work.** Let a large batch use spare capacity without delaying a new urgent request for another assistant. Offer retry budgets by assistant and a way to move a stalled task to another assistant safely.
- [ ] **Try two approaches.** Let two assistants solve the same tricky request in isolation. Compare previews and results against identical checks. Only the selected version can enter the merge queue.
- [ ] **Investigate without editing.** Ask “Why is export slow?” and get a report with evidence. Turn a recommendation into a linked task without requiring a code change to finish the investigation.

## How the terminal should feel

[See the current board](art/board.svg). Press **f** to combine status, requester, assistant, branch and batch filters. **F1** searches actions by name or purpose.

Keep VibeQ’s three-bar mark. Use quiet colors, readable labels and distinct symbols so the board also works without color. On a narrow terminal, use the grouped list. Keep the selected task steady when another agent finishes. Use arrows to move, Enter to inspect and Esc to return. Show only actions that work on the current selection.

## How to tell whether it works

**Local project** — Submit three requests, one from a bot. Have two touch the same setting. Close and reopen VibeQ. Find the conflict in **Needs me**, choose an outcome and verify that the third request could finish independently. Both requesters should see the same result and be able to find the decision later. Repeat with a dropped bot connection and confirm there is still only one card for its request.

**Connected project** — Split a feature into three PRs for saving a setting, displaying it and updating help. Request a change to the first PR. The second should wait for fresh checks, the help update should move ahead, and the parent should stay open until its selected finish line is met.

## Advanced reference for contributors

- **Bot integration.** Build on the [MCP tools](bots.md#advanced-reference-for-connector-authors) and [submission and status commands](../README.md#advanced-cli-reference). Keep task ownership, separate grants and decision IDs intact across new transports.
- **PR integration.** The [original plan](../plan.md#3-merge-locally-and-track-remote-delivery) publishes the shared target branch. For independently reviewable PRs, create a separate branch per change before updating the target. Keep direct local merging available. Track the host’s PR number, review status and latest checked revision separately from the task number.
- **Conflict review.** Keep the original changes and the proposed resolution available for comparison. If an agent edits the combined result, review those edits and rerun the relevant checks before merging. Invalidate an approval if the proposed resolution changes.
