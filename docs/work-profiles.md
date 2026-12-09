# Choose your assistants

Open VibeQ in your project and type `/setup`. New projects open the setup screen on first launch. You can also open it with `vibeq setup`.

1. Select **General work** and press **Enter**. Choose an installed, signed-in assistant: **Claude** (Claude Code) or **Codex**.
2. Choose **Assistant default** for model and effort if you’re unsure. A model is the version of the assistant. Higher effort gives it more time to think.
3. Choose **Save settings**. You can now describe a change in your own words.

Use the arrow keys to move, **Enter** to choose, and **Esc** to go back. Leaving the main setup screen with **Esc** discards your edits. You can reopen setup at any time. Saved choices apply to new tasks in this project.

## Have Claude handle design

For example, choose **Codex** for **General work**. Then choose **Design and frontend → Claude → sonnet → high** and save. Start a request with **Design:** to give it to Claude:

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

Each job can have its own model and effort. For example, pick **Making plans → Claude → opus → high** and keep review on its default. With a fresh setup, VibeQ also checks the change for whitespace errors. A project can supply its own automated tests. The task mode controls when VibeQ asks for approval and whether it runs verification.

If setup lists an assistant as **not installed**, you can save your choices now. Install its app and sign in on the computer running VibeQ before giving it a task. The model picker offers Claude model names or, when available, models listed by your installed Codex app. You can also enter a model name from your account.

VibeQ saves these choices for you. For a shareable example or developer integrations, see the [saved settings example](examples/claude-frontend/config.json) and [advanced command reference](custom-commands.md).
