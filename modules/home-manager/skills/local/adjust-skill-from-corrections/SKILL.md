---
name: adjust-skill-from-corrections
description: Update a custom coding skill using the user's corrections in the current conversation. Use when asked to capture feedback, remember corrected coding preferences, or reconcile a skill with how the user corrected the agent's work.
---

# Adjust a skill from corrections

Turn the user's corrections from this conversation into focused, reusable skill
edits. Follow [edit-custom-skills](../edit-custom-skills/SKILL.md) to find the
skill's source, edit it, and validate the result. That workflow applies from any
working directory.

## Identify the correction

Read the relevant conversation and any corrected code or diffs. Identify:

- what the agent did
- what the user wanted instead
- when the difference matters

Base the rule on the user's statements and edits. The agent's own suggestions
count only if the user adopted them.

If the user changed their mind, use their latest explicit correction. Keep the
scope they gave: a requirement for one API, framework, or project stays limited
to it. Separate lasting preferences from temporary workarounds and one-time bug
fixes. If the conversation does not contain the correction, ask for it.

Choose the target skill from the user's request, the language, and the corrected
behavior. Read its source and related examples. Ask the user when:

- several skills could own the rule and the choice would change their behavior
- no existing skill fits, in which case propose the scope of a new one first

## Update the skill

State the desired behavior, when it applies, and any limits. Replace or refine
the rule that caused the mistake so that only one rule covers the topic. Fix
examples and references that contradict it, and leave unrelated guidance alone.
Write the rule itself, not a history of past mistakes.

Generalize only as far as the correction supports. Suppose the user says, "hoist
this environment read because both branches need it." This supports sharing
identical setup while keeping the same call count and execution order. It does
not mean every environment read belongs at startup.

Add or change an example when the user asks for one, or when the rule is unclear
without it. Keep the example inside the skill's directory and link to it from the
rule. Check executable examples with the language's usual tools.

## Finish the change

Run the checks from the shared editing workflow. Compare the diff with what the
user actually said, then report:

- which correction led to which rule
- the source files changed
- the checks you ran
- any correction you could not resolve, and why
