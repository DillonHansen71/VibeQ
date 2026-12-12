# Choose your assistants

Open VibeQ in your project and type `/setup`. New projects open the setup screen on first launch. You can also open it with `vibeq setup`.

1. Select **General work** and press **Enter**. Choose an assistant you already use, such as **Grok**, **OpenCode**, **Claude Code**, or **Codex**. Sign in through that assistant first.
2. Choose **Assistant default** for model and effort if you’re unsure. A model is the version of the assistant. Higher effort gives it more time to think.
3. Choose **Save settings**. You can now describe a change in your own words.

Use the arrow keys to move, **Enter** to choose, and **Esc** to go back. Leaving the main setup screen with **Esc** discards your edits. You can reopen setup at any time. Saved choices apply to new tasks in this project.

## Choose who works on the next request

Open **/assign**. Pick a role to send the whole request to that assistant. Choose **auto** to let the planner divide the request among your configured assistants. Choose **project** to return to your usual routing. This choice applies to the next request you submit or save for later.

For example, select **Vibes** under **/mode**, choose **auto** under **/assign** and ask “Save a weekly email preference and display it in settings.” If the planner splits the work, the plan shows each assignment and which parts wait for others. Open **/inbox** to review it before work starts.

## Have Claude handle design

For example, choose **Codex** for **General work**. Then choose **Design and frontend → Claude Code → sonnet → high** and save. Start a request with **Design:** to give it to Claude:

> Design: Make the sign-in button easier to find on a phone.

An ordinary request such as “Add a weekly email reminder” goes to general work. The older `[ui]` prefix also selects design work.

## Give different jobs to different assistants

| In setup | What the assistant does | Default |
| --- | --- | --- |
| General work | Makes the requested change. | The assistant you choose. |
| Design and frontend | Handles requests beginning with **Design:**. | Same as general work. |
| Making plans | Proposes the initial steps and plans any repairs. | Same as general work. |
| Reviewing changes | Checks whether the result meets the request. | Same as general work. |
| Fixing failed checks | Applies the repair plan. | Same assistant and settings that did the work. |

Each job can have its own model and effort. For example, pick **Making plans → Claude Code → opus → high** and keep review on its default. With a fresh setup, VibeQ also checks the change for whitespace errors. A project can supply its own automated tests. The task mode controls when VibeQ asks for approval and whether it runs verification.

## Add an installed assistant

Open a role in `/setup`. VibeQ detects supported assistants on your computer. If yours is missing, choose **Add an installed assistant…** and enter the name you use to start it, or its full path. Choose **Save settings** to remember the assistant for this project. **Assistant default** keeps its own model and effort settings. An unlisted assistant needs a command that reads the task from standard input and prints the response. Optional model and effort overrides for such commands use `--model` and `--effort`.

When you choose Grok, OpenCode, Claude Code, or Codex, VibeQ asks the installed harness for its model choices. Select a named model to see its reported effort levels. Grok uses the model capabilities cached by its CLI. OpenCode uses the variants reported for each provider and model. If a tool or version does not publish choices, you can use its default or enter a value it supports.

VibeQ saves these choices for you. For a shareable example or developer integrations, see the [saved settings example](examples/claude-frontend/config.json) and [advanced command reference](custom-commands.md).
