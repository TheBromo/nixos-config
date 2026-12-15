---
name: chipmind-debug
description: Diagnose and fix Chipmind application bugs, including backend failures, UI reproduction, console and network inspection, and verification after a fix.
---

# Debug Chipmind

Use `diagnosing-bugs` to reproduce and fix the problem. Read the checkout's
documentation for the affected architecture, router, service, and tests. Read
`docs/backend-debugging.md` if you need to attach a debugger to the backend.

## Set up the environment

Use `chipmind-run` when you need to start or restart an instance. Throughout the
investigation, keep using its exact origin, state, runtime prefix, and processes.

Follow the host's rules for choosing a browser. Use `chipmind-chrome-setup` in a
dedicated subagent when you need to prepare the Chrome debugger, or when you see an
Unauthorized page or a 401 response. That subagent handles
the credentials and authentication. Continue with the browser and the redacted
status it returns, and keep the setup details out of the main agent's context.

## Delegate small tasks

Delegate a task when it has a clear end and the subagent has the tools and access
it needs. Provide the checkout, origin, target conversation, scope, and expected
result.

| Task | Result |
| --- | --- |
| Trace a failing request through the backend | Path from route to service, with files, line numbers, and relevant tests |
| Reproduce a UI problem once | Exact steps, expected and actual results, and redacted console and network evidence |
| Run a focused regression check | Command, exit status, relevant output, and paths to any saved files |

The main agent owns the diagnosis, the combined changes, and the final
verification. Subagents complete their own tasks and do not delegate further.

Run tasks one at a time when they use the same browser tab, files, or server. While
a subagent sets up a session or reproduces a UI problem, do not touch its browser.
You can inspect independent source code in the meantime.

If a subagent lacks the tools or browser access, do the task yourself and report
the limitation. This does not apply to credentials, which must be handled as
described in `chipmind-chrome-setup`.

## Reproduce and verify

1. Open the target conversation and inspect the page with `take_snapshot`.
2. Repeat the reported interaction.
3. Use fresh console and network output to find the failing request or UI state.
   Use `evaluate_script` to inspect specific parts of the page or its state.
4. After the fix, reload the page and repeat the same interaction.
5. Check the rendered result, fresh console and network output, and the focused
   regression check.
