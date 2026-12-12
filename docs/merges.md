# Put requests in order and review conflicts

You can work entirely in your project. The board, queue, decisions and change previews need no hosting account.

## Start a second request when the first is ready

Imagine you want people to choose weekly emails, see their choice on the settings screen and read a new help page. The screen needs the saved choice. The help page can start now.

1. Submit **“Save each person’s email schedule. Keep the choice when they sign in again.”**
2. Type **“Show the saved schedule on the settings screen.”** Press **Ctrl+O** while typing or open **/after** before typing.
3. Look for **Save each person’s email schedule**. The list puts selected requests and those with similar wording first. Press **Space** to select it and **Enter** to save the order. Your draft stays in the prompt. Press **Enter** to submit it.
4. Submit **“Explain weekly emails on the help page.”** The previous selection applied only to the screen. The help request can start independently.
5. Open **/queue**. The screen says which request it needs. When the schedule merges, the screen starts from the updated project.

Select more than one request to wait for all of them. Each must merge into the same branch and destination. If you chose [GitHub delivery](github.md), a published PR still needs to merge and pass verification before dependent work can start.

**Change the order** by selecting a saved or waiting request on the board and pressing **w**. Use **Space** to change a selection or **c** to clear all selections. Press **Enter** to save or **Esc** to cancel. Clearing the last wait lets a queued request start immediately. A saved request stays in Backlog until you press **s**. If a prerequisite is saved, start that one too.

You can change the order up to the moment the worker starts. VibeQ stops you from creating loops such as two requests waiting for one another. If the project loses an earlier merge, restore the missing change before retrying.

## Read the queue

Open **/queue** or press **Tab** in **Needs me**. Press **Tab** again to return to your decisions.

| You see | What to do |
| --- | --- |
| **→ 1 · Queued** | The first local change eligible to merge. The order is an estimate. The worker checks the current project when each change reaches the front. |
| **! Approve merge** | Press **Enter** to review that part, **d** to inspect edits and **m** to queue the merge. |
| **! Conflict** or **! Review fix** | Press **Enter** and follow the choices below. |
| **↳ Waiting** | Look below the title for the steps it needs. Other ready work can proceed. |
| **PR open** or **Review PR** | Open the change and press **p** for the [pull request](github.md). |

**After merge** shows which steps can continue when this change lands. A step with two remaining prerequisites still has to wait for the second one. Tasks in Backlog always need you to start them.

## Compare edits before you merge

Open **/overlaps** or press **o** in the merge queue. Suppose two assistants have both updated **Email schedule.md**. Check whether one changed the default schedule while the other described the old default.

1. Use **↑↓** to choose a file. Read the requests and the destination below it.
2. Press **Enter** to see just that file. **Tab** switches between the saved edits. **Esc** returns to the list.
3. Press **i** on the edit you want to find in the current queue. Open it to review the request or ask for a change. Press **g** in **Shared files** to refresh the comparison.

The list uses saved changes headed for the same branch and project, including separate parts of one request and VibeQ-managed PRs. It stays still while you read. A shared file can merge cleanly. Two different files can also affect the same behavior. Keep checking the result.

Work that hasn't produced a saved version yet won't appear. A partial-results notice means some revisions or paths could not be compared. For example, refresh and review outside edits to a [GitHub PR](github.md) before relying on that version.

## Decide what to keep when edits overlap

Suppose one request added weekly emails and another added daily emails to the same setting. You want both options.

- **Ask me** is the default. Open **Needs me** with **i** on the board. Select the conflict and press **Enter**. Discuss what to keep or press **x** for a private fix you can inspect first. Accepting an agreed resolution in the discussion authorizes the assistant to resolve and merge it.
- **Propose a fix** prepares a private version automatically and always waits for approval. Choose this under **/conflicts** for new local requests. VibeQ makes one attempt. If it cannot verify the fix, it explains what needs attention.

When a proposal is ready, read the explanation, check results and warnings. Press **d** and use **Tab** to compare the proposed fix, the original request and the changes already on the branch. Press **Esc** to return.

- **Enter** requests another version. Try “Show daily first and preserve existing weekly subscriptions.” Sending a message about a private proposal always requests a revision.
- **a** approves the version shown. If someone merges another change while you review, VibeQ labels the earlier version **Previous conflict fix** and blocks approval. Press **x** to update it with the last instructions or **Enter** to give new ones. Inspect the result and approve it separately. If the project changes after approval, VibeQ pauses again before merging.

For an edit already applied by someone else, VibeQ checks the current result and avoids creating another copy.

## What the checks cover

In **Vibes** and **Vibing**, an assistant reviews the repaired version. VibeQ runs the affected request’s checks, including combined checks when this is the last required part. It also looks for earlier VibeQ requests that changed the conflicting files and reruns the saved checks it can identify. Check commands run in private project copies. Use these features in projects whose assistants and commands you trust.

A warning calls out outside edits, incomplete history or missing checks. Look closely at those changes. A check can only cover what it tests. **Vibe Maxing** skips review and project checks. VibeQ still checks the shape of the repair and rejects new conflict markers.

### Advanced reference

The queue shows the estimated local merge order across branches. It also includes approvals, dependent parts, and managed GitHub pull requests. Independent ready work can pass a paused request. A branch reserved for recovery waits for its existing merge attempt.

Conflict history uses up to twelve relevant first-parent commits and eighty conflicting files. Private versions are retained under `refs/vibeq/fixes/`. The worker checks the original candidate, target and proposed revision before delivery. A change to any of them invalidates the decision. A conflict during a [GitHub revision](github.md) follows the separate PR review and publication flow.

See the [delegation commands](delegation.md#order-requests-and-review-local-fixes) and [custom command settings](custom-commands.md).

