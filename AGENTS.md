# Working on VibeQ

These instructions apply throughout the repository. Read them before making changes.

## Design for people who do not code

Assume the person setting up VibeQ can describe the change they want but may have never written code. Offer named choices, working defaults, and concrete examples in the app. Keep shell commands, scripts, JSON, Git internals, and provider-specific flags behind those choices whenever possible. Write the primary documentation around what a person wants to accomplish and what to select next. Put optional implementation details in a clearly labeled advanced reference. Test the same path a first-time user will take.

## Maintain the changelog

Before finishing a change, decide whether someone using, upgrading, or maintaining VibeQ needs to know about it. If so, update [CHANGELOG.md](CHANGELOG.md) in the same change.

- Add a short bullet under `Unreleased`. Use `Added`, `Changed`, `Fixed`, or `Removed` as appropriate. Describe the observable effect and any action the reader needs to take.
- Include new commands, TUI behavior, bug fixes, configuration or storage changes, and changes to installation, upgrades, or contributor workflows. Formatting, internal refactoring, and test-only changes can skip an entry when behavior and workflows stay the same.
- If related work already has an unreleased entry, revise that bullet to describe the combined result.
- When preparing a release, move its entries into a section named for the Git tag and release date, then start a fresh `Unreleased` section.
