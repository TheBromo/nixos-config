---
name: file-pr
description: File a concise pull request. Use when the user asks to file, open, or create a PR.
---

<!-- Source: https://github.com/t3dotgg/tstack/blob/main/skills/file-pr/SKILL.md -->

# File PR

Before filing, check whether a PR for this branch already exists. Review the
diff locally against the base branch (usually `origin/main`) to make sure its
contents match the goal.

PR titles usually become commit messages, so follow the repository's title
conventions. Look at recently merged PRs and Git history for examples. Prefer a
concise, human-readable title that explains why the change matters:

BAD

> ❌ perf(server): negotiate permessage-deflate on the websocket

GOOD

> ✅ perf(server): cut websocket frame size by 70%+ with gzipping

Open the description with a simple explanation of the problem based on the
user's original prompt, then briefly explain the solution. Do not lead with an
implementation inventory:

BAD

> ❌ Removed implicit workspace carry-over from every "new thread" entry point (cmd+n / cmd+shift+o, sidebar v1/v2 buttons, command palette). New threads inherit only the project from context; branch, worktree, and env mode always come from the configured defaults. Deleted buildContextualThreadOptions, startNewThreadInProjectFromContext, and the v1 sidebar's seed-context machinery.

GOOD

> ✅ My "new worktree" default was ignored when starting new threads on existing worktrees. Super unintuitive. Now your preferences always apply.

## Changes for humans and agents

Inspect the complete diff against the intended base, including every commit in
the PR. Keep the opening overview to one short paragraph explaining the problem,
resulting behaviour, and why it matters. Follow it with a visible `## Changes`
summary, then a collapsed file-by-file reference for other agents.

Write the visible summary around related behaviour or areas of the codebase.
Explain what changed and its effect in plain language. For a small PR, naming a
few files can be clearest. For a large PR, summarize by feature, module, or
folder; group related tests, fixtures, generated outputs, and documentation.
For example, describe a test folder as covering legacy document compatibility
and selection behaviour instead of listing each test file. Mention individual
files or symbols only when they help a human understand the change. Keep
material behaviour changes and limitations visible rather than burying them in
the reference. The summary must stand on its own without expanding the details.

Use this structure, adapting the summary to the size of the change:

```markdown
## Overview

Opening saved diagrams now uses the new renderer while preserving annotations
from older documents.

## Changes

- The renderer handles diagram layout and drawing in a cancellable worker.
- Tests in `tests/diagrams/` cover legacy document compatibility and selection.
- Diagram documentation explains the renderer and saved-document behaviour.

<details>
<summary>File-by-file changes (for agents)</summary>

- `src/diagrams/render.ts`: Runs layout and drawing in a cancellable worker.
- `tests/diagrams/legacy.test.ts`: Checks older documents retain annotations.
- `tests/diagrams/selection.test.ts`: Checks selection highlighting.
- `docs/diagrams.md`: Documents rendering and saved-document compatibility.

</details>
```

Inside the `<details>` block, include one bullet for every changed file,
including additions, deletions, generated files, and lockfiles. Describe a
rename in one bullet with both paths. Use full repository-relative paths and
explain the substantive change in each file; do not replace individual entries
with folders or globs here. Leave the block collapsed by omitting the `open`
attribute, and keep blank lines around its Markdown content so GitHub renders
the bullets. Base both descriptions on the final diff. Before submission,
verify that the visible summary explains the overall change and the collapsed
reference accounts for every changed file.

Include a brief Verification section stating how you proved the change (repro
command output, temporary test run before cleanup, scenario run, or
before/after captures). When no permanent test cleared the repo's bar, write
`Tests kept: none` and show the proof instead.

End the description with the model name and harness that made the changes, for
example `Created with <model> in <harness>.` Include subagent models that wrote
part of the change. Use the human-readable model name reported by the harness,
runtime info, or model catalog rather than a raw slug. Treat models reported by
the harness as public by default; do not omit or replace a known model name
because it is newer than your training cutoff or unfamiliar. Use the harness
name alone only when the harness does not expose a model identity, and never
substitute another model's name.

Before submission, check the title, description, quotes, and attachments for
secrets and private details.

Open a real PR rather than a draft so review bots run. If `gh pr create` fails
because the GraphQL rate limit is used up, open it through REST with
`gh api repos/<owner>/<repo>/pulls -f title=... -f head=... -f base=... -F body=@<file>`. If the user also asked
to babysit it, continue with the `babysit-pr` skill.

Do not post a follow-up PR comment unless it serves the user's request. When a
comment is needed, use the `leaving-pr-comments` skill.
