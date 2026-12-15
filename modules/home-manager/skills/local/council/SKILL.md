---
name: council
description: Get independent reviews or feedback from two models made by different providers, then act on their findings. Use when the user says "council".
---

# Council

Ask two strong models from different providers to help with the user's request.
This is usually a review or a request for feedback. The models are called
delegates below.

## Prepare the work

Before a review, address open PR comments, fix known problems, and run the
relevant checks. The council should see the updated code. If the user wants to
replace the implementation and explore new ideas, do not fix code that will be
thrown away.

## Choose the delegates

Use the council members named in the user's instructions. Otherwise, use the
latest Claude Opus and the latest GPT Sol, both with high reasoning effort.

Run them through these API versions of the tools, not the subscription versions:

| Model | Tool | Provider |
| --- | --- | --- |
| Claude | `claude_api` | Amazon Bedrock |
| GPT | `codex_api` | Azure OpenAI |

If a provider or a named member is unavailable, tell the user. Do not replace it
with another model.

## Start the reviews

Start both delegates in parallel:

- **In T3 Code,** call `orchestrator_capabilities` to find the models on the
  `claude_api` and `codex_api` provider instances. Then call `delegate_task` once
  for each model.
- **Elsewhere,** run both commands in read-only mode. The ID of the current Sol model
  is usually the `model` setting in `~/.codex/config.toml`.

  ```bash
  claude_api -p --model opus --effort high --permission-mode plan "<brief>"
  codex_api exec -s read-only -m <sol-model> -c model_reasoning_effort=high "<brief>"
  ```

Give each delegate the user's request and the context it needs. Keep the work
read-only when you ask for a review or feedback. For a code review, also ask for a
score out of 10.

## Handle the results

Do not sit idle while you wait. When the first result arrives, check its findings
against the code and decide what to fix. Do not edit files while a delegate is
still reviewing the same checkout.

If the user's instructions say not to wait for a delegate, continue without it.
Treat a late result as feedback and do not record its score.

Summarize the useful findings, any disagreements, and the next steps you
recommend. If you agree with a recommendation, make the change. Then start a fresh
review in a new session. Include the earlier findings and what you did about each
one. Repeat until all delegates are satisfied. Each full review pass counts as one
round.

Keep the work within the original scope. Push back on suggestions that would
expand it.

## Report the scores

If the work ends in a pull request, add this section to its description, just
before the line that names the model and harness:

```markdown
## Council review

Rounds: 2

| Delegate | Round 1 | Round 2 |
| --- | --- | --- |
| Claude Opus | 7/10 | 9/10 |
| GPT Sol | 8/10 | 10/10 |
```

Write `no score` if a delegate did not give one. Never make up a score. If the PR
is already open, edit its description instead of posting a comment. If there is
no PR, include the results only in your final reply.
