---
name: leaving-pr-comments
description: Format and write GitHub comments posted on the user's behalf. Use whenever leaving comments on GitHub, including pull request comments, inline review comments, and replies to reviewers or bots.
---

<!-- Source: https://github.com/t3dotgg/tstack/blob/main/skills/leaving-pr-comments/SKILL.md -->

# Leaving PR comments

Start every comment you write on the user's behalf with this note, so readers
know that an agent wrote it:

```md
> [!NOTE]
> 🤖 **<model> responding on behalf of <user>**

Actual comment starts here.
```

Replace `<user>` with the user's name or GitHub login. Replace `<model>` with the
readable name of the model that wrote the comment, as reported by the harness,
runtime information, or model catalog. A name that is new or unfamiliar to you is
still safe to use. If the harness does not report a model, use the harness name
alone. Never guess a model name.

Keep the attribution inside the note and your reply below it. The attribution
line must start with the robot emoji. Do not add a second attribution, a heading,
a horizontal rule, or a signature.

## When to use the note

Use it for:

- top-level PR comments
- inline review comments
- replies to reviewers and bots
- explanations posted before you resolve or dismiss feedback

Leave it out of PR descriptions, commit messages, and text the user asked you to
post word for word without attribution.

## Write the comment

- Start with the conclusion.
- Point to the relevant code, behavior, check, or reproduction.
- Keep it short. Skip filler, routine thanks, and progress updates.
- Make clear which statements you verified and which are your judgment.

## Post the comment

1. Check the whole comment, including quotes and attachments, for secrets and
   private details.
2. Preview the final Markdown to confirm that quotes and blank lines render
   correctly.
3. Post it and confirm that GitHub returned a comment or review URL.
4. Resolve the review thread, if appropriate, only after the reply is posted.
