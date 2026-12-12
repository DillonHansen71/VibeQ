# Turn a list into work for several assistants

Finish **/setup** and type **/batch**. Try these three lines together.

> - Save a weekly email preference
> - Show the saved weekly email preference on the settings screen
> - Make a printable receipt

Press **Ctrl+S** to review the three cards. This step uses your project settings and the words you entered. It doesn't call an assistant or start work.

## Decide who should do what

1. **Check the requests.** Move with the arrows. Press **e** to edit a request or **g** to give it a goal like “My choice is still there when I reopen the app.” Save the edit with **Ctrl+S**. The goal goes to the assistant and appears in quick review. It doesn't create an automatic test.
2. **Check the suggestions.** If you chose a design assistant in setup, the settings screen may go to that assistant. Read the reason under the selected card. Press **a** to change the choice. **Let VibeQ assign** lets the planner split that card into parts when work starts. **Project routing** uses your usual rules. **Enter** chooses for one card and **Shift+A** applies the choice to all.
3. **Choose which cards to keep.** VibeQ leaves out repeats within the list and matches to open requests on the same branch and destination. It ignores capitalization and extra spaces when comparing the full request, including its goal. Press **Space** to change any selection. Check a repeat before you include it.
4. **Choose an order.** Press **o** twice for **Order possible overlaps**. In this example, the settings screen waits for the preference to merge. The receipt can start alongside the preference. The final preview shows exactly which cards will wait.

![VibeQ batch preview showing the settings screen assigned to Claude Code, a potential overlap and the goal to check after reopening the app](art/batch.svg)

| Choose | What happens |
| --- | --- |
| **Start together** | The worker fills available slots as soon as prerequisites allow. |
| **Run in order** | Each card waits for the previous included card to merge. |
| **Order possible overlaps** | Cards wait for earlier included cards that share distinctive words. |

**Already working on the preference?** Leave out the repeated card. Select the settings screen, press **w** and look for the earlier request, even if it came from a different batch. Press **Space** to select it and **Enter** to save. Only the screen waits for that request. Combining two cards keeps the waits from both.

Overlap hints come from descriptions. They can miss a connection or suggest one that doesn't matter. VibeQ leaves suggested waits on existing requests unchecked. Use **Shift+J** or **Shift+K** to move a card down or up. Press **x** to combine it with the preceding included card using that card's role. Press **u** to undo the last card edit. **?** shows the controls. Once assistants save changes, [compare shared files](merges.md#compare-edits-before-you-merge).

## Save now and start when ready

Press **Ctrl+S** on the card list for **Save for later**. Read the scrollable confirmation, including the destination, checks and any waits. **Esc** goes back. **Enter** saves all selected cards together. To queue them immediately instead, choose **Queue now** with **s** on the card list and press **Enter** twice.

Batches start with **Review plans first** and ask for approval on each local merge, even if your usual settings differ. On the card list, **m** switches to **Start after planning**. **p** opts into your project's usual local merge and publishing settings. To work with GitHub PRs, [choose delivery](github.md) before opening **/batch**. Each publication still needs approval. Waiting for a card means waiting for its merge, including when opening PRs is that card's finish line.

Reopen **/batches** to find the group, then press **Enter**. The counts show how many cards are done, saved or waiting for a decision. Press **s** and confirm to start the remaining saved cards. A card you [paused or cancelled](../README.md#change-what-starts-next) stays out of the queue. You can also open one card and press **s** to start it alone. Press **i** on a group or inside its card list to see just that batch’s decisions. **Tab** switches to its merge queue. One request can have several decisions. **Enter** opens the selected item and **v** gives a quick review. Press **Esc** to go back. Use **/inbox** from the main prompt for all decisions in the project.

## Start from text you already have

- Paste a list at an empty prompt, or press **Ctrl+N** to take your current draft into the editor. Type one request per line. Bullets and numbered lists work too. Indent supporting details below a request.
- Choose **Tab** in the editor to keep the whole text on one card. Press **Ctrl+S** to review it.
- Return to the original list with **Esc**. Editing that source or changing how it's split resets individual edits. Press **Esc** again to close. **/batch** resumes the draft during this session. Save to Backlog to keep it after quitting.

## Advanced CLI reference

Preview the requests, then save a reviewed list with a stable retry key.

```sh
vibeq batch --preview --ordered "Save an email preference" "Show the saved preference"
vibeq batch --ordered --backlog --from "Planner" --request-id email-42 --json \
  "Save an email preference" "Show the saved preference"
```

- `batch` accepts 1–50 request arguments, or `--stdin` for one list up to 1 MiB. Each request can contain up to 16,000 bytes including the goal. CLI and [bot](bots.md) submissions include **every** supplied card. Remove unwanted repeats after preview.
- Use `--priority`, `--branch`, `--deliver`, `--assign` and `--after` to apply choices across the group. Repeat `--after` for several existing requests. `--ordered` adds the previous card as a prerequisite.
- The default is `--mode vibes`. Choose `--mode vibing` to start after planning. `--project-merge` opts into the project's automatic merge and publishing preferences. Explicit `--mode vibe-maxing` skips checks and requests automatic local merges.
- `--json` returns `batch_id` and `task_ids` in order. Repeating the same sender, key and inputs returns the original receipt. `vibeq start-batch <batch_id>` starts the remaining saved cards. `vibeq history <batch_id>` finds the group's requests.
- `vibeq batches --json` lists the groups, newest first. Add a batch ID to get one group with `counts` and its `cards` in the original order. `needs_input` counts cards, `decisions` counts questions and approvals. `open` includes saved and paused cards. `done` includes cards delivered for review.
- `vibeq inbox --batch <batch_id> --json` shows only that group’s actionable decisions. `vibeq queue --batch <batch_id> --json` keeps the project’s merge positions so you can see when other work is ahead.

