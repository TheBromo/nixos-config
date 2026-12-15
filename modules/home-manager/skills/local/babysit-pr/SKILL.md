---
name: babysit-pr
description: Watch a pull request for review comments and failing CI checks, and fix them. Use when the user asks to monitor, watch, or babysit a PR.
---

<!-- Source: https://github.com/t3dotgg/tstack/blob/main/skills/babysit-pr/SKILL.md, changed to react to review comments and failing checks only and never merge -->

# Babysit a PR

Watch a pull request for failing CI checks and for comments from people and
review bots. Fix the problems that are real. The user decides when to merge, so
never merge the PR, enable auto-merge, or close it.

## Watch the PR

First, handle the comments, unresolved threads, and failing checks that are
already there. The watcher treats everything it finds on its first run as already
seen and reports only what comes later.

Then start `scripts/pr-wait` from this skill's directory, using its absolute
path. Run it through `python3`, because installing the skill removes the script's
executable bit.

```bash
python3 <skill-dir>/scripts/pr-wait <pr> [--repo owner/name] --until any-change
```

The script prints one line per new event and exits after the first poll that
finds one. In Claude Code, run it with the Monitor tool and
`timeout_ms: 3600000`, so that each line wakes you. In other tools, run it as one
long command.

Use only this script to wait. Do not write your own polling or `sleep` loop. Run
one watcher per PR. If the script says that another process already watches the
PR, leave that process running and do not start a second one.

When the watcher reports something:

1. Act on new comments, reviews, threads, replies, and failed checks.
2. Ignore everything else, such as passing checks, a review bot that finished
   without comments, or new commits on the base branch. The exception is a merge
   conflict, which you should report to the user.
3. Start the watcher again. Do this after every event, after you push, and after
   a resumed session. It remembers what it reported, so you will not miss events
   that arrived in between.

If an event needs no action, restart the watcher and end your turn without a
message. Do not post or report that you are still waiting.

Stop when the PR is merged or closed, or when the user tells you to. Do not wait
for review bots to finish.

## Fix failing checks

Read the log with `gh run view <run-id> --log-failed`, and reproduce the failure
locally when you can. If the PR caused the failure, fix it and push.

Some failures have nothing to do with the code, such as runner timeouts, network
errors, or a check that also fails on the base branch. Rerun such a job once with
`gh run rerun <run-id> --failed`. If it fails again, or if the PR did not cause
the failure, tell the user instead of changing code.

## Respond to comments

Check every finding against the source before you change anything.

- **If the finding is right,** fix it, push, and reply with what changed. Leave the
  thread open so that the reviewer can confirm the fix.
- **If you dismiss the finding,** reply with the reason and resolve the thread.

Resolving a thread requires its ID, which only the GraphQL API provides:

```bash
gh api graphql -F owner=<owner> -F repo=<repo> -F pr=<n> -f query='
  query($owner: String!, $repo: String!, $pr: Int!) {
    repository(owner: $owner, name: $repo) {
      pullRequest(number: $pr) {
        reviewThreads(last: 100) {
          nodes { id isResolved comments(first: 1) { nodes { databaseId body } } }
        }
      }
    }
  }'

gh api graphql -f id=<thread-id> -f query='
  mutation($id: ID!) {
    resolveReviewThread(input: {threadId: $id}) { thread { isResolved } }
  }'
```

Use the `leaving-pr-comments` skill for every comment you post for the user.

Macroscope is a review bot whose findings cite rules stored in the repository. If
`.macroscope/check-run-agents/*.md` exists, read those rules before you reply to
one of its findings.

### Keep the PR small

Review feedback can make a PR grow one small fix at a time. Fix real bugs in the
use case the PR is meant to support, and prefer fixes that remove or narrow code.
Prove that each fix works before you push it. Add a permanent test only when it
meets the repository's standard for tests, not for every fix.

Decline other requests with a written reason, and list them as possible
follow-ups. These often include:

- tests the repository does not need, where you should cite its testing standard
- guards for edge cases that do not matter
- extra integrations or compatibility
- minor performance improvements

## Work around GitHub rate limits

`gh pr view` and `gh pr checks` use GitHub's GraphQL API. If you reach its limit,
use the REST API, which has a separate limit:

| Information | Command |
| --- | --- |
| Review comments | `gh api repos/<owner>/<repo>/pulls/<n>/comments` |
| Top-level comments | `gh api repos/<owner>/<repo>/issues/<n>/comments` |
| Checks | `gh api repos/<owner>/<repo>/commits/<sha>/check-runs` |

## Hand the PR back

When you have handled all open comments and the failing checks you can fix, tell
the user that the PR is ready for them to merge. Mention any check that still
fails.
