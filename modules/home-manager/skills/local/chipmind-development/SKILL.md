---
name: chipmind-development
description: Select developer workflows when working on the Chipmind repository, including backend, frontend, Chipgraph, and RTL Canvas investigations.
---

# Chipmind development

Use this guide to choose the right skill and documentation for a task in the
Chipmind repository. The code and documentation in the current checkout are the
source of truth.

The root `skills/` and `subagents/` directories belong to the agents inside the
Chipmind product. They are not instructions for the coding agent working on the
application.

## Choose a workflow

If a task matches several rows, combine them and read only the documents that apply.

| Task | Skills | Read first |
| --- | --- | --- |
| Start, reuse, or stop an app instance | `chipmind-run` | The Makefile and `scripts/run_app.sh` |
| Set up browser authentication or the Chrome debugger | `chipmind-chrome-setup`, in a dedicated subagent | `docs/auth.md` |
| Diagnose a bug or inspect browser, console, or network behavior | `chipmind-debug` | Documentation for the affected area |
| Write a failing reproduction and find its cause | `diagnosing-bugs` | Backend or frontend test guidance |
| Change the Python backend, CLI, tools, or evaluations | `python` | `docs/backend-architecture.md` |
| Change TypeScript or the frontend | `typescript` and `vercel-react-best-practices`, then `react-doctor` | Documentation for the affected area |
| Investigate an Explorer search failure from an exported conversation | None | `.agents/skills/explorer-failure-to-eval/SKILL.md`, if present, and `evaluations/chipgraph_search/README.md` |
| Investigate a Chipgraph query or builder | None | `docs/chipgraph.md`, `chipgraph-builder/README.md`, and `subagents/explorer.md` |
| Investigate RTL Canvas or a diagram | None | `docs/rtl/rtl-canvas.md`, `docs/rtl/rtldrawoverview.md`, and `subagents/illustrator.md` |
| Investigate authentication or request routing | `chipmind-debug` | `docs/auth.md` and the relevant router and service. For single sign-on (SSO), also `deployment/Caddyfile` and `deployment/edge-compose.yml` |
| Design a difficult module boundary or test boundary | `codebase-design` | The code on both sides of the boundary |
| Change terminology or an architecture decision record | `domain-modeling` | The existing glossary and decision records |
| Review a branch | `code-review` | The requested diff |
| Investigate security | `security-audit` | The code within the requested scope |

## Delegate small tasks

Give a subagent a small, well-defined task when it has the tools and access it
needs. Tell it which checkout to use, what it receives as input, what is in scope,
and when the task is done. Ask for a specific result:

| Task | Result |
| --- | --- |
| Extract data from a conversation export | Original search prompt, report, metadata, and event references |
| Check a fact in the graph | Exact query, observed facts, design and commit, and any differences |
| Trace a request | Path from route to service, with files, line numbers, and relevant tests |
| Reproduce a problem | Command, redacted output, conclusion, and paths to saved files |
| Start an instance | The result described in `chipmind-run` |
| Authenticate a browser | The result described in `chipmind-chrome-setup` |

The main agent checks the evidence, chooses the fix, combines the changes, and
verifies that the original bug is gone. Subagents complete their own tasks and do
not delegate further.

Run independent, read-only investigations in parallel. Run tasks one at a time when
they use the same browser or server, edit test cases, or regenerate task sets.

If you cannot delegate, do the work yourself and tell the user about the
limitation. Browser authentication is the exception. Follow the stricter rules in
`chipmind-chrome-setup`.
