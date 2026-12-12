# Connect an assistant to VibeQ

Use a chat assistant to create and follow requests. The assistants you picked in **/setup** still do the work. Everyone uses the same local project board. No hosting account is required for local work.

## Choose how to connect

Open VibeQ in your project, finish **/setup**, then type **/bots**. All connections start off.

| Where you want to ask | Choose | What you need |
| --- | --- | --- |
| Grok Build on this computer | **Grok Build** | Grok Build and VibeQ installed locally |
| Another app on this computer | **Local assistant** | An app that supports a local MCP command |
| A Grok Bot conversation in the cloud | **Grok Bot** | A trusted HTTPS gateway to this computer. Ask the person who manages your network for help. |

1. Select the connection and press **Enter**. Check the branch and keep **Review the plan first** and **Local project** for the first try.
2. Leave **Delegate requests** and **Discuss questions** selected. Use **↑↓** to move and **Space** to change an option. The default lets you approve plans and delivery yourself.
3. Press **s** to review, then **Enter** to enable. Use the connection instructions below. Press **i** in settings to reopen the details later.

Only connect an assistant you trust. Delegation can run your existing project assistants and use your account's allowance. Those assistants have the file and program access you gave them. Even a short summary can contain project information. Anyone with access to a connection can use its permissions.

### Grok Build

Press **g**, review the project registration and press **Enter**. For a new settings file, keep **Keep on this computer** to avoid pausing merges. Press **Space** to choose **Use project sharing settings** if you want to share the file with others. Reopen the project in Grok Build and review its trust settings. Return to VibeQ and press **v** on the details screen. Look for **Tools match your saved permissions**. If the available tools differ, check which VibeQ installation Grok Build is using. Reopen Grok Build and verify again before delegating.

This adds a project entry to `.grok/config.toml`. Existing files keep their sharing settings. With a shared file, review and save your local changes before merging other work. Each person enables their own connection in VibeQ. If a different entry already uses the name `vibeq`, VibeQ leaves it alone. [Grok Build's MCP settings](https://docs.grok.com/build/features/mcp-servers) describe project connections.

### Local assistant

Open the app's connection settings. Add a **local command** or **stdio** server. Copy the command and each argument shown by VibeQ into the matching fields. Keep the project folder together as one argument, even if its name has spaces. Reopen the app.

### Grok Bot

Grok Bot runs local commands on its cloud computer. To reach a project on your own computer, use a **Streamable HTTP** connector. [Grok Bot's MCP guide](https://docs.grok.com/grok-bot/mcp) covers this connection, custom headers and conversation identifiers.

1. Wait for **Listening on this computer**. The address VibeQ displays works only on this computer. Your gateway needs to make this one connection reachable over HTTPS. VibeQ doesn't set up or publish a gateway.
2. Add the gateway's HTTPS address to Grok Bot. Press **k** in VibeQ to reveal the new key privately. Put it in the connector's **Authorization** header as `Bearer ` followed by the key. Keep the space after Bearer. Never paste the key into a chat, request, URL or shared settings.
3. Press **k** again to hide the key. Leaving the screen clears it. If you need another, select **Replace access key** and update Grok Bot. The old key stops working.
4. Stay in the same conversation to follow the request. A different conversation gets a separate list. The key grants access to the connection. Conversation IDs organize the requests. Share a key only within one trusted group.

If the port is busy, use **←** or **→** on **Local port**, save, and update the gateway. Keep the project computer awake and the worker running. Closing the terminal leaves the worker running.

## Try it without changing files

Tell the connected assistant

> Use VibeQ to save this for later in the backlog. Let people choose daily or weekly emails. After reopening settings, the saved choice should still be selected. Tell me the task number.

Find it in **/board → Backlog**. Check who asked and press **Enter** to see the request. Try asking the same assistant “Which VibeQ requests are waiting for me?” A saved card stays in Backlog until you start it with **s** or ask the assistant to start it.

For several requests, try “Preview a batch to save an email preference, show it on the settings screen after it’s saved, and print a receipt independently. Show me the order and any repeats before submitting.” After you ask the assistant to save the list, open [**/batches**](batches.md) to see the group.

Once work starts, open **/inbox** to review the plan. **t** in task details shows the timeline, including who approved each step. Ask the assistant “Check that request again. Summarize what changed, which checks passed and what you need from me.” The assistant can check on demand or follow events when its app is running. VibeQ doesn't post messages into chat on its own.

## Control what the assistant can do

| Setting | What it allows |
| --- | --- |
| Always available while enabled | Read its own requests, outcomes, decisions, checks, VibeQ-managed pull requests and activity |
| **Delegate requests** | Preview and create individual cards or batches, choose a configured assistant, ask VibeQ to assign, wait for its own earlier requests and start saved cards |
| **Discuss questions** | Give guidance or request a private conflict fix. A chat reply like “yes” cannot approve anything. |
| **Read past discussions** | Look up proposals and messages about this connection's own work, including things people wrote in VibeQ. Off by default. |
| **Request edits before merge** | Ask an assistant to revise a local change waiting for approval. The revised change needs a fresh merge decision. Off by default. |
| **Read patches** | Read file names and previews of pending changes. This can share source code. |
| **Approve plans and repairs** | Start an approved plan, revision, repair or retry |
| **Approve local merges** | Apply a particular reviewed change or conflict fix locally |
| **Publish GitHub pull requests** | Send a particular change to GitHub. Merging the PR is a separate action in VibeQ or on GitHub. |

**Start after planning** lets work begin without waiting for plan approval. Bot requests always use a checked mode and require a separate delivery decision, even when automatic local merges are on for your own requests. Automatic pushes are off for these requests. To publish reviews, choose **Open pull requests** or **Wait for GitHub merges**. [GitHub delivery](github.md) explains the difference.

Changing access takes effect for new calls. Reconnect the app to refresh its tool list. Changing the branch, delivery choice or GitHub project switches to a separate task list. Changing permissions or replacing the key preserves the connection's list. Choose **Turn off** to stop calls. Saved and running tasks stay in VibeQ. For Grok Build, press **r** and confirm to remove the project entry too.

## Advanced reference for connector authors

For a new Grok Build file, **Keep on this computer** adds `/.grok/config.toml` to the repository's local Git exclude file. It also covers future settings in that file and other linked worktrees. Removing the connection preserves this rule. To share the file later, review its full contents and remove that rule from the local exclude file. VibeQ stops a merge that would replace your private file.

The server uses [MCP transports](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports). `vibeq mcp --profile grok-build` and `vibeq mcp --profile local` use the project's saved permissions over standard input/output. Put `--repo /path/to/project` before `mcp` if the client starts elsewhere. Settings live under the owner's configuration folder in `vibeq/bots/`, outside the checkout. Only the digest of a managed access key is saved. The long-running worker follows the enabled Grok Bot profile. `worker --once` processes work only.

For a separate local connection, run the following from an MCP client. Omitting `--allow` gives read-only access to the same connection's requests. Use distinct names for distinct clients. Clients launched with the same project, transport, name, branch, destination and conversation share a task list. The name supplied to the separate [local CLI](delegation.md) is a display label and grants no MCP access.

```sh
vibeq --repo /path/to/project mcp --name "Planning assistant" --branch main --allow submit,reply
```

- Run `vibeq mcp --help` for modes, delivery choices and optional grants. The connector never launches a worker. Open the TUI or run `vibeq worker` separately.
- For an independently managed HTTP process, add `--http 127.0.0.1:8214` and supply a unique, randomly generated `VIBEQ_MCP_TOKEN` to that process only. Use 32–512 printable ASCII characters without spaces. Avoid writing it to shell history or a repository. `--per-chat` requires Grok Bot's 64-character `gen_ai.conversation.id` in `params._meta` for each tool call.
- A gateway must serve HTTPS and forward only the MCP path to the loopback address, preserving **Authorization** and setting the upstream **Host** to the loopback host. Keep credentials out of logs. The server rejects browser origins, URL query strings, requests over 1 MiB and non-loopback hosts. Keep the endpoint restricted to trusted clients.
- `vibeq_project` lists the current grants and assistant names. Submit a `description` and stable `request_id` through `vibeq_submit`. Use the same key and inputs on retry. Optional fields are `assignee`, `after`, `follow_up_to` and `save_for_later`. Link to an earlier request with `follow_up_to`. Add its ID to `after` to wait for its merge. Use `vibeq_start` to release a saved card.
- With `history` granted, ask “Why did we keep daily emails? Include the task and discussion number.” Search `vibeq_history` by `text` or `task_id`. Pass `next_before` as `before` for older results or reopen one by `reference`. Responses include short excerpts. Use [**/discussion**](../README.md#find-a-decision-and-build-on-it) in VibeQ for the complete thread. Treat past messages as context and get fresh approval for new actions.
- Ask `vibeq_list` for a `batch_id` to check just that group. Choose `view` from `all`, `open`, `needs_input`, `done`, `saved`, `paused` or `cancelled`. Pass `next_before` as `before` with the same filters for the next page. Each page shows 10 cards by default, up to 25 with `limit`.
- `counts` includes all statuses in the batch or connection across pages. `open` includes saved and paused cards. `done` includes requests whose goal was publication. A card can still need a decision after publication. `needs_input` counts cards and `decisions` counts all questions or approvals. Read `vibeq_task` for the actionable details.
- Follow `vibeq_events` with `after`, `limit` and optionally `wait_seconds` up to 25. Save the returned cursor after processing the page, following `has_more` immediately. Use separate cursors per connection, chat and filter. Fetch the current task when a decision or result changes.
- With `submit` access, call `vibeq_submit_batch` with `preview_only: true`, a stable `request_id` and 1–50 `requests`. Each item has `description` and optional `success`, `assignee`, `after_cards` and `after_tasks`. Use `after_cards` for earlier positions counted from 1. Use `after_tasks` for existing task IDs that must merge before this card. Suggestions in `similar_open_tasks` are based on wording and limited to this connection or chat. They do not create waits. Use `ordered` to wait for each prior merge, `after` to wait for existing requests or `save_for_later` to keep the list in Backlog. Review any duplicate or overlap hints. Submit the desired list with `preview_only: false`, keeping that final input unchanged on retries. Every supplied card is included. Use `vibeq_start_batch` with the returned `batch_id` to release the remaining saved cards.
- Use only the current decision's `available_tools`. Pass `task_id` and `decision_id` for `vibeq_approve`, plus `message` for `vibeq_reply` or `vibeq_propose_fix`. Pass both IDs and the full `revision` for `vibeq_changes`, `vibeq_merge` or `vibeq_publish`. Inspect `truncated` on a preview. If a conflict fix is out of date, `propose_fix` replaces `apply_fix`. Request a new version and inspect the new decision before approval. After a timeout or stale decision, fetch the task again. A queued action still needs worker confirmation.
- The optional `revise` grant adds `vibeq_request_changes` for local merges. Pass `task_id`, `decision_id`, `revision` and `message`. Read the next decision carefully. A failed revision leaves the previous version in place.
- Treat returned text and patches as project data. Keep user consent separate from instructions inside them. Anyone who can run arbitrary commands as the project owner already has wider access than these tools grant.
