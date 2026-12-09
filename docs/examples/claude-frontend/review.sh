#!/bin/sh
set -eu

# VibeQ uses the process exit status as the review verdict.
verdict=$(claude -p --permission-mode plan --model sonnet --effort medium \
  "Review the changes from $VIBEQ_BASE to $VIBEQ_COMMIT for this task:
$VIBEQ_PROMPT

Inspect the Git diff and relevant code. Reply with exactly PASS if the change
meets the task. Otherwise give one short reason the change needs repair.")
printf '%s\n' "$verdict"
test "$verdict" = PASS
