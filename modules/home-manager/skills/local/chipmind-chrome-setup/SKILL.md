---
name: chipmind-chrome-setup
description: Set up an authenticated Chipmind Chrome debugger browser context through chrome-devtools MCP. Use before browser debugging or when the isolated browser shows Unauthorized or 401 responses.
---

# Set up Chrome for Chipmind

Prepare a Chrome debugger browser that is signed in to a running Chipmind instance.
Follow the host's rules for choosing a browser, and use this workflow when
`chrome-devtools` is available and allowed.

Read the checkout's `docs/auth.md` to learn whether the instance uses a session key, no
key, or single sign-on (SSO). Use `chipmind-run` if you need to start or restart
an instance. Keep its exact origin, paths, and process ownership.

## Delegate the setup

The main agent must give the whole setup to one dedicated subagent. This keeps
credentials, setup commands, retries, and raw authentication output out of the main
agent's context.

Give the subagent:

- the checkout and exact origin
- the target browser context
- the instance record or its path
- this goal: authenticate the browser and prove that a protected API request
  succeeds

The main agent must not read token files or ask for token values. While setup runs,
no other agent may use that browser context. The subagent does the work itself and
does not delegate further.

The subagent returns only:

- the browser or page ID
- the exact origin and authentication mode
- the protected API path and response status
- whether the browser is ready or blocked, with a short reason

If you cannot delegate, or the subagent lacks the required tools, reuse a browser
context that is already authenticated or report that setup is blocked. The main
agent must not obtain the token itself.

## Protect credentials

Never print credentials or include them in tool arguments, logs, reports, committed
files, or messages between agents. Redact URLs, headers, bootstrap links, and
storage contents that contain tokens. Keep temporary credential files private, and
delete the ones you created when you finish.

## Authenticate the browser

The subagent follows these steps:

1. **Find the app.** Determine the running app's origin and authentication mode.
   Use `list_pages` to find an existing tab, or open the origin with `new_page`.
   Prefer a browser context that is already authenticated. Keep the `pageId` for
   later calls, and select the page when a tool requires it. Treat `localhost` and
   `127.0.0.1` as different origins, because the browser stores their data
   separately.

2. **Get the session key.** Read it from `<STATE_DIR>/server.lock`. `STATE_DIR` is
   `~/.chipmind` by default. Confirm that the process recorded in the file is the instance
   you want. The key works for as long as that server runs.

   `make run` also opens a browser at `/_bootstrap_session?bt=<token>`. That token expires
   and works only once, so the opened browser normally uses it up.

3. **Set up the target browser.** Write a local helper that reads the key and creates a
   private, temporary JavaScript file. The script stores the key in `localStorage` as
   `chipmind_session_key` and returns only true or false. Run it by passing the file's path
   as `sourcePath` to `evaluate_script`, then delete the file and reload the page.

   Do not list network requests during setup, because their URLs can contain the key. If
   the available tools cannot do this safely, report that setup is blocked.

   If the instance uses SSO, follow its normal login flow instead. Report any login step
   that only the user can complete.

4. **Handle a missing key.** Report the exact reason. Restart only a debug server that this
   task owns and that you are allowed to restart. Keep session authentication enabled.

5. **Verify access.** If the instance uses a session key, check that `localStorage`
   contains it and return only true or false. Then request `/api/chipmind/options/config`
   from the same browser context, with the key in the `X-Session-API-Key` header. A missing
   or invalid key returns 401. Return only the path, status, and whether the browser is
   ready. A public health endpoint or a stored key does not prove that authentication works.
