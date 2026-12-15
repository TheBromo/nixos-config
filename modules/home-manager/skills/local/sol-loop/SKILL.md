---
name: sol-loop
description: Have GPT Sol review code changes for bugs, fix the valid findings, and repeat within a fixed budget. Use when the user says "sol loop".
---

# Sol loop

Make a change more correct before, or sometimes after, opening a pull request.
GPT Sol reviews the code, you fix the findings that hold up, and Sol reviews the
new version.

Make the smallest change that fixes each real problem. Push back when a finding is
wrong or would expand the scope.

## Budget

- Run at most 3 rounds. The first round covers the whole change. Later rounds
  cover only changed code and open findings.
- Extend to 5 rounds if the user asks. You may also extend when a `blocker` or
  `should` finding with evidence is still open and it concerns security,
  permissions, authentication, data loss, shared state, or concurrency.
- Stop early when a round returns only `nit` findings. Declined nits and fixes to
  comments, documentation, or formatting do not need another round.
- Use one reviewer. It must not start subagents or other reviewers.
- Keep a ledger with the ID, severity, and outcome of each finding. Add usage
  figures if the tool reports them, but never estimate them.

## 1. Define the scope

Run `git status --short`. Do not stash, discard, or include unrelated changes. If
you can separate the change by path, review only those paths. Otherwise, stop and
ask the user.

Run `git fetch origin`, then find the base commit:

- **Pull request:** Run `gh pr view <n> --json baseRefName,headRefOid`. Check out
  the branch only if the working tree is clean. Confirm that `HEAD` is the PR's
  latest commit, or is ahead of it only by this change. The base is
  `git merge-base HEAD origin/<baseRefName>`.
- **Local branch:** The base is `git merge-base HEAD origin/<default-branch>`.
- **No remote:** Use the base the user names. If the change is entirely
  uncommitted, use `HEAD`.

Review everything from the base to the working tree within those paths, including
untracked files. Use the same diff command in every round.

Describe the intent and what is out of scope in one or two sentences. Run the
checks that cover the change, and confirm that the relevant tests actually ran. Fix
anything the change broke before you ask for a
review. Tell the reviewer about missing checks and checks that already failed.

## 2. Start the reviewer

Use the latest GPT Sol with high reasoning effort unless the user named another
model. Look up the model ID instead of hardcoding it. On the command line, the
`model` setting in `~/.codex/config.toml` is usually the current Sol model.

Run it through `codex_api`, which uses Azure OpenAI. Use Claude through
`claude_api`, which uses Amazon Bedrock, only if the user asks for it. If you
cannot reach the API version, tell the user. Do not switch to the subscription
version (`codex` or `claude`) or to another provider.

### In T3 Code

1. Call `orchestrator_capabilities` and find the model on the `codex_api`
   provider instance. If the T3 tools are not listed, try this call once anyway
   before using the command line.
2. Call `delegate_task` with `role: "review"`, `mode: "async"`, and a new
   `clientRequestId`. Do this in every round.
3. Save the returned `taskId`. The returned `childThreadId` only identifies where
   the result is stored, so do not send the next round to it.

Do not use `t3_thread_send`, `create_threads`, or `t3_thread_launch` for reviews.

### On the command line

Run the review from the repository:

```bash
codex_api exec -s read-only -m <sol-model> -c model_reasoning_effort=high "<brief>"
```

Save the session ID from the output header, or from the `--json` output. Use it in
later rounds:

```bash
codex_api exec resume <session-id> "<prompt>"
```

If the user asked for Claude, use these commands:

```bash
claude_api -p --model opus --permission-mode plan "<brief>"
claude_api -p --permission-mode plan --resume <session-id> "<prompt>"
```

### While the review runs

Do not edit the files under review, poll for a result, or start a second
reviewer. Wait for the completion notice. A timeout, an error, or an empty reply
does not count as approval. If the review fails, cancel it, confirm that it
stopped, and start again with the ledger.

Record the provider, model, and effort only if the tool reports them.

### First-round brief

Include all the context, because a T3 reviewer cannot see your conversation:

```text
Review only. Do not edit, commit, push, comment on PRs, or start subagents.

Repository: <absolute path>
Base: <sha>
Intent: <intent>
Out of scope: <scope>
Checks: <results>

Run `git diff <base> [-- <paths>]` and `git status --short`. Read untracked
files and the surrounding code.

Look for bugs, broken callers, and behavior that does not match the intent.
Skip style unless it hides a bug. Prefer the smallest change. Flag code, tests,
and guards that the intent does not need.

Use these severities:
- blocker: the intended use case is wrong.
- should: a real bug within the intent that callers will hit.
- nit: everything else, including unrelated paths, rare cases, small
  performance costs, and extra compatibility.

Reply in this format and keep finding IDs stable:
VERDICT: APPROVE or CHANGES
S1 [blocker|should|nit] <file>:<line> <claim>. Fix: <suggestion>
```

## 3. Respond to findings

Check each finding and its severity yourself. A finding about an unrelated path, a
rare case, or a small cost is a nit, whatever label it came with.

- **Agree:** Make the smallest fix for the problem that was shown. Prefer to
  delete or narrow code instead of adding a lock, cache, helper, or option. If the
  intent calls for a test, add one that fails without the fix.
- **Disagree:** Explain why, with evidence such as a file and line, a test, or
  command output. Do not agree only to end the loop.
- **Nit or out of scope:** Decline it in one line and list it as a follow-up.

Update the ledger. Run the checks and `git diff --shortstat <base>` again. If the
review made the diff grow, look for code to cut before you continue.

## 4. Run the next round

Start another round only if the budget allows it and at least one of these is
true:

- A `blocker` or `should` finding is open.
- Code that affects behavior changed.
- The last approval does not cover the current behavior.

Start a new `delegate_task` in T3 Code, or resume the saved session on the command
line. Send the first-round brief, the ledger, the same base diff, and the changes
since the last round. Mark each ledger entry as `fixed:`, `disagree:`, or
`declined:`, and include the evidence.

Ask the reviewer to look only at open findings and changed code. It should mark
each earlier ID as `resolved` or `still open: <reason>`.

## 5. Finish

The loop ends in one of two ways:

- **Agreement:** The reviewer approved the current behavior, no `blocker` or
  `should` finding is open, and you have no concerns of your own.
- **No agreement:** A finding is still disputed after two replies, or the budget
  ran out. Summarize both sides in two or three lines each and let the user
  decide. Running out of budget is not approval.

Do not commit or push during the loop. Do so after agreement only if the user asked
you to commit, push, ship, or update the PR. When you push to a PR, add this line to its
description, above the line that names the model:

```markdown
Reviewed with sol-loop: <N> rounds with <model>. Verdict: approved.
```

Add `on <effort>` after the model only if you verified the effort level.

Report:

- the number of rounds and the model
- what changed because of the review, and the diff size before and after
- fixed and declined findings, with reasons
- usage, or that the tool did not report it
- whether you pushed
