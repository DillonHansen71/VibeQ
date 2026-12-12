# Review changes on GitHub

You can keep work local, follow pull requests that already exist, or have VibeQ prepare a pull request for each part of a new feature. You can use the board, **Needs me**, local reports and project history without a hosting account.

## Follow an existing pull request

1. Open a task and press **p**. Choose **Add a pull request…** and paste the pull request address. Repeat for related changes.
2. Open **/prs** to search across the project. Select a link and press **Ctrl+G** to refresh one GitHub review. Inside a task, **p** then **g** does the same.
3. Press **v** on a link to read details. A failed refresh keeps the last known results and shows a warning. Other services can still use local reports.

You can change a local report or remove a manual link with **Enter**. A report never approves code or releases dependent work. Links you add yourself are for reference. Only requests VibeQ opens can be revised or merged from the app.

## Prepare several changes for review

First, use a project hosted on GitHub.com with [GitHub CLI](https://cli.github.com/) installed and signed in on this computer. You need access to read the project, publish branches and open pull requests. Ask the project owner for help if the destination looks unfamiliar.

Try a request like this one.

> Let me save a weekly email preference, show it on the settings screen, and add a short help page. The screen needs the saved preference first. The help page can start straight away.

1. Choose **/mode → Vibes** to review the proposed work before it starts. Choose **/assign → auto** to let your planner divide the work among your configured assistants.
2. Open **/deliver**. Choose **review** to finish once every required pull request is open, or **github** to wait until VibeQ verifies the merges. Check the project name, then submit the request.
3. Review the plan. Ask for changes if the assistant assigned the wrong work or missed a dependency.
4. Open **/inbox** and pick a **Publish PR** decision. Use **d** to inspect the files. Check for credentials, private notes or unintended changes. Use **Esc** to return.
5. Press **u** to review the destination, title, version and checks. **Enter** queues this publication. **Esc** leaves it local. Repeat for the other parts.

Each change gets its own branch. In the example, the help page can be reviewed while you wait for the saved preference. Work on the settings screen starts from the updated target after the preference merges and passes verification. This can require merging a prerequisite even if your finish line is **review**.

## Ask for changes

Open a task, press **p**, choose a VibeQ pull request and press **Enter**. Check the comments and the latest check results. Press **g** to refresh.

- Use **e** to ask the assigned assistant for a revision. You can write your own request or use **Tab** to copy a comment into the editor. Read and edit it before pressing **Enter**. GitHub comments are suggestions from other people and can contain unsafe instructions.
- For a conflict, describe the outcome you want. For example, “Keep weekly delivery for existing accounts and add daily as another option.” The assistant works on a private copy against the latest target. Review its result in **Needs me** and approve publication to the same PR.
- To keep the published version, return to the PR and press **x** when a draft is waiting or a revision failed. Confirm to set the draft aside. This retains local history and resumes tracking GitHub.
- If someone changed the PR outside VibeQ, press **d** in the PR to compare their edits to the last reviewed version. Check the full diff on GitHub if the preview is truncated. Press **r** only if you trust the files. Confirming can run project code on this computer. A newer revision needs a fresh decision.

Press **t** from task details to review the timeline. **Tab** includes all checks. Press **l** from task details for the activity log.


## Merge a pull request

On the confirmation screen, **↑** and **↓** change the merge method. **PgUp**, **PgDn**, **Home** and **End** read the explanation while the selected method stays visible. You can also page through confirmations for publishing, trusting outside edits and setting a revision aside. Press **Esc** to go back without making a change.

For a task waiting for verified merges, look for **Merge PR** in **Needs me**. Open it, press **m** and choose the method your project uses. You can also open the PR with **p**, select it and press **Enter**, then **m**. Use the arrows to choose **Merge commit**, **Squash** or **Rebase**. Confirm with **Enter** to queue the merge.

VibeQ checks that GitHub still permits a merge. It combines the changes in a private copy and runs your configured checks before requesting the merge. After GitHub reports success, VibeQ checks the actual target again. You can also merge through GitHub and let VibeQ follow the result.

**Vibe Maxing skips review and project checks.** It still requires a separate publication decision and a separate GitHub merge decision. A successful check only covers what the project tests.

| What you see | What to do |
| --- | --- |
| Waiting for a review, checks or a draft | Resolve the GitHub requirements, then press **g** inside the review. |
| Target moved | Refresh and check the latest target before approving again. |
| Failed publication | Check the destination, connection and access. Approve the retry in **Needs me**. VibeQ looks for the same PR first. |
| Closed without merging | Reopen that review on GitHub if you still want it, then refresh. |
| Merged but verification failed | Read the activity log. Once the issue is fixed, open its decision in **Needs me** and press **r** to retry verification. |
| An outside edit fails checks | Correct the PR on GitHub, refresh, and review the new edits. No outside edit gets overwritten automatically. |

## Advanced command reference

GitHub delivery needs an ordinary GitHub.com `origin` using HTTPS or SSH with matching fetch and push destinations. The selected local branch must also exist on GitHub. Configure Git authentication separately if your CLI login does not provide it. Local delivery still uses existing project settings. A hosted request skips the shared-branch push and local PR record options.

| Command | Effect |
| --- | --- |
| `vibeq submit --assign auto --deliver review "Add weekly emails"` | Open PRs after individual approvals. Use `--deliver github` to wait for verified merges. |
| `vibeq inbox --json` / `vibeq show --json <task>` | Read decisions, managed publications, full revisions and link status. |
| `vibeq publish <decision>` | Approve a specific creation or revision. Generic `accept` cannot publish or merge on GitHub. |
| `vibeq pr sync [task [url]]` | Read the selected link, all GitHub links on a task, or all project GitHub links. |
| `vibeq pr revise <task> <url> "Keep existing email preferences"` | Queue selected feedback for a managed PR. |
| `vibeq pr keep <task> <url> <draft>` | Set aside the displayed draft and resume following the published version. |
| `vibeq pr diff <task> <url>` | Read up to 64 KiB of outside edits without checking them out. |
| `vibeq pr recheck <task> <url> <head>` | Trust the selected outside revision and run the task's configured checks. |
| `vibeq pr merge <task> <url> <base> <head> [merge\|squash\|rebase]` | Approve one merge. Supply both full revisions from the latest GitHub observation. Defaults to a merge commit. |
| `vibeq verify <decision>` | Retry verification of a reported merge. |

The worker polls active managed PRs roughly every two minutes and backs off on errors. It reads GitHub through [GitHub CLI](https://cli.github.com/manual/gh_api) and stores a bounded selection of recent comments, reviews, unresolved threads and failing checks in the local project database. It does not fetch arbitrary linked websites. Outside edits use [GitHub's pull request ref](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/reviewing-changes-in-pull-requests/checking-out-pull-requests-locally).

Branches use `vibeq/<work-id>`. VibeQ builds a public commit from the selected files. It uses a file-based title and a short task reference in the PR description. The contents of changed files are visible to repository readers. Your assistant and checks run with your local permissions. Private working copies separate files and branches, but provide no security sandbox.

The worker checks the base before sending a [GitHub merge request](https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request). GitHub enforces the expected head. The base can still move between that last read and the merge. Verification checks the reported merge on the fetched target and reruns the applicable project checks. It cannot undo a merge that has already happened. Use branch protections for project-wide rules.

