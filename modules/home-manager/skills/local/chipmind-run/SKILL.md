---
name: chipmind-run
description: Start, reuse, or stop a local Chipmind development instance, including concurrent instances on one machine with isolated ports, state, runtime containers, and cleanup.
---

# Run a Chipmind instance

Provide a working instance of the requested checkout without disturbing other
instances on the machine.

Before you choose any settings, read the checkout's Makefile, `scripts/run_app.sh`,
`docs/backend-debugging.md`, and the relevant configuration and runtime code. The
names below describe the current implementation, so confirm that they still match
the checkout.

## Delegate the startup

Delegate startup when the subagent can launch a process that keeps running after it
finishes. Provide the checkout, the required features, and the processes and files it
may control. If its processes would not survive, start the instance in
a terminal owned by the main agent. You can still delegate separate checks of
prerequisites and ports. Subagents do not delegate further.

The subagent returns:

- the checkout, commit, and instance ID
- the backend and frontend URLs
- the paths for state, configuration, and workspace
- the readiness result and log path
- a lasting process handle and the exact steps to stop the instance
- credential paths, but never credential values

## Isolate the instance

1. **Look for an existing instance.** Check listening ports and known run records.
   Reuse an instance only if its checkout, configuration, and features match. A port
   that responds is not enough evidence. For a new instance, choose an ID that no
   active run uses.

2. **Choose free ports.** Pick separate ports for the backend, the frontend, the VS Code
   server, and `debugpy` if you need it. The VS Code server uses port 8001 unless you set
   `OH_VSCODE_PORT`. Test that you can bind to each port on the chosen interface just
   before launch. Another process can still take a port first. If that happens, choose a
   new port and update every reference to it. Never stop the other
   process. Use the same browser origin, including hostname and port, for
   authentication and tests.

3. **Create a private directory.** Put it outside tracked source files. Use it for
   configuration, state, cache, workspace, process ID, logs, and the run record. Make
   configuration and credential files readable only by their owner. Keep the real `HOME`
   so that dependencies and credentials still resolve.

4. **Isolate stored data.** Set `STATE_DIR` to a path in the private directory. The
   server also writes `server.lock` there, which contains its session key. Never print
   that key.

   Inherited settings can point to another instance. Check `OH_*`, `CHIPMIND_*`, and
   `SESSION_API_KEY`, and remove the ones you do not need from the new process's
   environment only. A `.env` file in the checkout can restore them. If you supply every
   required setting yourself, set `PYTHON_DOTENV_DISABLED=1` to prevent this.

5. **Use a private configuration.** Pass its path through both Make's `CONFIG_FILE` and
   the backend's `OPENHANDS_CONFIG_FILE`. Leave the checkout's configuration unchanged,
   and copy only the settings the task needs. Keep session authentication enabled.

6. **Use a private workspace and process file.** Set `WORKSPACE_BASE` and
   `BACKEND_PID_FILE` on Make's command line. Otherwise, instances share `~/workspace`,
   and runs from the same checkout share a process ID file.

7. **Avoid build conflicts.** Prefer a separate checkout for each instance. If instances
   must share one, build them one at a time with the same inputs.

## Choose the tools

The agent's tools run as processes on the host and need `tmux` and `openvscode-server`.

For work that does not need electronic design automation (EDA) tools, set
`EDA_PROVIDER=none`. Otherwise, those tools run in a container with the fixed name
`edacontainer`. The tool wrappers also contain that name, so changing only
`EDA_CONTAINER_NAME` makes them use the wrong container. The container must mount the
instance's workspace. Coordinate with the run that owns the container, and never replace
it to start yours.

## Launch the instance

Use a terminal or process session that stays open, and keep its handle. This example runs
without EDA tools:

```sh
env STATE_DIR="$instance_dir/state" CACHE_DIR="$instance_dir/cache" \
  OPENHANDS_CONFIG_FILE="$instance_dir/config.toml" \
  OH_VSCODE_PORT="$vscode_port" PYTHON_DOTENV_DISABLED=1 \
  make run USE_VITE=1 EDA_PROVIDER=none \
  CONFIG_FILE="$instance_dir/config.toml" \
  WORKSPACE_BASE="$instance_dir/workspace" \
  BACKEND_HOST=127.0.0.1 BACKEND_PORT="$backend_port" \
  BACKEND_DEV_PORT="$frontend_port" \
  BACKEND_PID_FILE="$instance_dir/backend.pid"
```

Do not preview this with `make -n run`. Make still runs the recipe lines that contain
`$(MAKE)`, so the app would start.

`make run` opens a browser and authenticates it. To use an isolated debugger browser
instead, delegate its authentication to `chipmind-chrome-setup`.

You can also run `make start-backend` and `make start-frontend` in separate sessions.
Pass matching settings to both and keep both process handles.

Make sure that Vite connects to the chosen backend and uses the requested frontend
port. Vite may silently choose another port, so check which one it uses.

To attach a debugger, add `DEBUG_BACKEND=1 DEBUG_PORT="$debug_port"`. The backend waits
for the debugger before it becomes ready. Attach and continue execution before you
decide that startup failed.

## Verify the instance

1. Wait for the instance with a time limit, and check that its process is still
   running.
2. Request `/ready` on the backend port until it succeeds. It returns 503 while the server
   starts. `/alive` and `/health` show only that the server is running.
3. Check the frontend's actual origin and its API proxy.
4. After authentication, make a protected API request to confirm that the application
   is ready.
5. If the task needs conversations or tools, also run a small operation that uses them. A
   working UI does not prove that they work.

If a check fails, record the error without secrets. Stop only the processes from the
failed run before you try again.

Save a run record for later use. Include the chosen paths, ports, process handles, and
cleanup steps, but no secrets.

## Stop the instance

1. Press Ctrl-C in the Make terminal, or use the equivalent in your process manager.
   This lets the launcher stop its child processes. If you started the services
   separately, stop each recorded process.
2. Confirm that the instance's ports are closed and that other instances still
   respond.
3. If a process does not stop, use the run record to confirm its identity and owner
   before you send a stronger signal. Never stop processes by a broad name or port
   pattern, and never run Docker cleanup for the whole machine.
4. After the processes exit, delete only this instance's temporary files. Keep any
   logs or state the user asked for.
