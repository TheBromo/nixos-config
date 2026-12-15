---
name: readability-loop
description: Make changed code easier for people to read, using GPT Sol as a reviewer over several rounds. Use when the user says "readability loop", or asks to make changed code easier for humans to read through a reviewer loop.
---

# Readability loop

GPT Sol reviews a change for readability. You refactor the code without changing
its behavior, then Sol reviews it again. The goal is to reduce how much a new
maintainer has to remember while reading, not to write fewer lines or add helpers.

Make the smallest refactors that help. Stay within the change, and push back when
a finding is not worth fixing.

## Example

This version is short but hides its intent:

```python
def calc(u):
    return sum(x["p"] * x["q"] * (0.9 if x["p"] > 100 else 1) for x in u if x["q"] > 0)
```

This version makes the rules explicit:

```python
BULK_DISCOUNT_THRESHOLD = 100
BULK_DISCOUNT_RATE = 0.10


def calculate_order_total(items):
    total = 0
    for item in items:
        if item["quantity"] <= 0:
            continue
        unit_price = item["price"]
        if unit_price > BULK_DISCOUNT_THRESHOLD:
            unit_price *= 1 - BULK_DISCOUNT_RATE
        total += unit_price * item["quantity"]
    return total
```

The second version is longer, but the business rules are easy to find and check.
Aim for this kind of change.

## Budget

- Run at most 3 rounds. The first round covers the whole change. Later rounds
  cover only changed code and open findings.
- Stop early when a round returns only `nit` findings.
- Use one reviewer, and keep a ledger as described under "Budget" in
  [sol-loop](../sol-loop/SKILL.md).

## 1. Define the scope

Follow "Define the scope" in [sol-loop](../sol-loop/SKILL.md) to find the base
commit, protect unrelated work, and choose one diff command for all rounds. Review
only changed code. Unlike in sol-loop, do not fix bugs you find. Report them to the
user, because this loop must not change behavior.

Describe the intent and what is out of scope in one or two sentences. Run the
tests, type checks, linter, and formatter, and record the results. Tell the
reviewer about any check that already failed.

If the repository already uses a tool that measures code, such as `ruff`,
`eslint`, or `lizard`, run it. Take a closer look at functions with:

- cognitive complexity above 15
- more than 50 lines
- more than 3 levels of nesting
- more than 5 parameters

These numbers are hints, not rules.

## 2. Start Sol

Follow "Start the reviewer" in [sol-loop](../sol-loop/SKILL.md), but use the brief
below. Always use the latest GPT Sol through `codex_api`. If it is unavailable,
tell the user instead of switching to another model or tool.

```text
Review only. Do not edit, commit, push, comment on PRs, or start subagents.

Repository: <absolute path>
Base: <sha>
Intent: <intent>
Out of scope: <scope>
Checks: <results>

Run `git diff <base> [-- <paths>]` and `git status --short`. Read untracked
files and the surrounding code. Follow the repository's conventions.

Read the code as a developer who has never seen it before. In changed code
only, look for things that make it hard to understand:
- names that hide intent, vague abbreviations, and inconsistent terms
- functions with more than one job, dense one-line expressions, and deep
  nesting that guard clauses could remove
- hidden state, side effects, and error handling that is easy to miss
- unexplained numbers and unnecessary abstractions, helpers, or layers
- comments that repeat the code, and missing comments where a choice or
  assumption is not obvious
- tests that do not show the expected behavior

Every refactor must preserve behavior and the public interfaces that exist at the
base commit. Add length or abstraction only for a clear gain. Skip cosmetic suggestions and matters of taste.

Example: replace a dense `calc(u)` with `calculate_order_total(items)`, using
named constants, a guard clause, and a plain loop.

Use these severities:
- blocker: a reader will probably misunderstand the behavior.
- should: the code is clearly hard to follow and the fix clearly helps.
- nit: everything else.

Reply in this format and keep finding IDs stable:
VERDICT: APPROVE or CHANGES
R1 [blocker|should|nit] <file>:<line> <problem>. Why hard: <reason>. Fix: <simpler form>

Finally, explain the data flow in three lines, as a new maintainer would. If
that is difficult, say where and why.
```

## 3. Respond to findings

Judge each finding yourself. Matters of taste, rarely used paths, and changes that
add length without a clear gain are nits.

- **Agree:** Make the smallest refactor that keeps the behavior. Prefer a better
  name, inlining, a guard clause, a named constant, or a deletion over a new helper
  or class.
- **Disagree:** Explain why, with evidence such as a file and line or a convention
  used elsewhere in the repository.
- **Nit or out of scope:** Decline it in one line and list it as a follow-up.

Run all checks again after each round. If a check that passed before now fails,
assume the refactor changed behavior and fix or revert it before you continue. Use
`git diff --shortstat <base>` to make sure the review is not inflating the diff.

## 4. Run the next round

Start another round only if the budget allows it, and either a `blocker` or
`should` finding is open or the code changed since the last approval.

Send it as described in "Run the next round" in [sol-loop](../sol-loop/SKILL.md),
using the brief above.

## 5. Finish

The loop is complete when Sol approves the current diff, no `blocker` or `should`
finding is open, and no check is worse than it was at the start.

If a finding is still disputed after two replies, or the budget runs out,
summarize both sides in two or three lines each and let the user decide. Running
out of budget is not approval. Push only if the user asked you to.

Report:

- the number of rounds and the model
- the refactors made, and the diff size before and after
- declined findings, with reasons
- check results, and any bugs you found
- Sol's summary of the data flow
- usage, if the tool reports it
