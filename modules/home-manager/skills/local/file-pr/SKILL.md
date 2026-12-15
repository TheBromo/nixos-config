---
name: file-pr
description: File a concise pull request. Use when the user asks to file, open, or create a PR.
---

<!-- Source: https://github.com/t3dotgg/tstack/blob/main/skills/file-pr/SKILL.md -->

# File a PR

## Check the branch

Check whether the branch already has a pull request. Then review the complete diff
against the base branch, usually `origin/main`, including every commit. Confirm
that the changes match the user's goal. If they do not, or if you find a bug, tell
the user before you file the PR.

## Write the title

PR titles often become commit messages, so follow the repository's conventions.
Look at recently merged PRs and the Git history for examples. Write a short title
that tells people why the change matters.

Avoid:

> perf(server): negotiate permessage-deflate on the websocket

Prefer:

> perf(server): cut websocket frame size by 70%+ with gzipping

## Write the description

### Overview

Start with one short paragraph. Use the user's original request to explain the
problem, then describe the new behavior and why it matters. Do not start with a
list of code changes.

Avoid:

> Removed implicit workspace carry-over from every "new thread" entry point
> (cmd+n / cmd+shift+o, sidebar v1/v2 buttons, command palette). New threads
> inherit only the project from context. Branch, worktree, and env mode always
> come from the configured defaults. Deleted buildContextualThreadOptions,
> startNewThreadInProjectFromContext, and the v1 sidebar's seed-context machinery.

Prefer:

> My "new worktree" default was ignored when starting new threads on existing
> worktrees. Super unintuitive. Now your preferences always apply.

### Changes

Add a `## Changes` section for human readers. Explain in plain language what
changed and what effect it has. Group related changes by behavior or area of the
codebase:

- For a small PR, naming a few files may be the clearest option.
- For a large PR, summarize by feature, module, or folder. Group related tests,
  fixtures, generated files, and documentation. For example, say what a test
  folder covers instead of listing each test.

Mention a file or symbol only when it helps the reader. Include every important
behavior change and limitation here, because readers may never open the detailed
list that follows.

### File-by-file details

Add a collapsed list for other agents, with one entry for every changed file.
Include deleted files, generated files, and lockfiles. Use full paths from the
repository root and say what changed in each file. Do not replace entries with
folders or glob patterns. List a renamed file once, with both paths.

Leave out the `open` attribute so that the list stays collapsed. Keep blank lines
around the Markdown inside `<details>` so that GitHub renders it.

### Verification

Add a short section that shows how you proved the change works. This can be
command output, a temporary test, a scenario you ran, or captures from before and
after. If you did not keep a permanent test because none met the repository's
standard, write `Tests kept: none` and show the other evidence.

### Attribution

End with the model and harness that made the change, such as
`Created with <model> in <harness>.` Include any subagent models that wrote part
of it. Use the readable model name from the harness, runtime information, or model
catalog, not its internal ID. A name that is new or unfamiliar to you is still
safe to use. If the harness does not report a model, use the harness name alone.
Never guess a model name.

### Example

```markdown
## Overview

Opening saved diagrams now uses the new renderer while preserving annotations
from older documents.

## Changes

- The renderer handles diagram layout and drawing in a cancellable worker.
- Tests in `tests/diagrams/` cover older documents and selection.
- The documentation explains the renderer and how saved documents behave.

<details>
<summary>File-by-file changes (for agents)</summary>

- `src/diagrams/render.ts`: Runs layout and drawing in a cancellable worker.
- `tests/diagrams/legacy.test.ts`: Checks that older documents keep annotations.
- `tests/diagrams/selection.test.ts`: Checks selection highlighting.
- `docs/diagrams.md`: Documents rendering and support for saved documents.

</details>

## Verification

<command and result, or other evidence>

Created with <model> in <harness>.
```

## Open the PR

Check that the title and description match the final diff, and that the text,
quotes, and attachments contain no secrets or private details.

Open a regular PR, not a draft, so that review bots run. If `gh pr create` fails
because of the GraphQL rate limit, use the REST API:

```bash
gh api repos/<owner>/<repo>/pulls \
  -f title=... -f head=... -f base=... -F body=@<file>
```

If the user also asked you to watch the PR, continue with the `babysit-pr` skill.
Post a separate comment only when the user's request calls for one, and use the
`leaving-pr-comments` skill to write it.
