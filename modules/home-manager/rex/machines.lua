-- Shared by the actions that work on any machine (new-worktree.lua and
-- open-folder.lua).
local M = {}

-- Runs `code` as a Rex script against one machine's server and returns its
-- result. Going through the CLI keeps "This Mac" correct: inside an action,
-- plain rex.* calls go to the machine that owns the focused session.
function M.on_server(host, code, args)
  local r = assert(rex.exec({
    "@rexBin@", "--server", host == "local" and "@localServer@" or host, "--autostart=false",
    "do", "--json", "--args", rex.json.encode(args or {}), "-e", code,
  }))
  assert(r.ok, r.stderr)
  return r.stdout ~= "" and rex.json.decode(r.stdout) or nil
end

function M.pick_host(title)
  local items = { { id = "local", title = "This Mac", icon = "terminal" } }
  for _, label in ipairs(M.on_server("local", "return rex.servers()")) do
    items[#items + 1] = { id = label, title = label:match("^[^.]+"), icon = "server" }
  end
  return rex.ui.pick({ title = title, placeholder = "Filter machines", items = items })
end

-- Lua for on_server scripts: run_hidden(command) runs a shell command on the
-- machine and returns what it printed. The command runs in a terminal that no
-- window shows; a machine without any session gets a temporary one to hold it.
M.run_hidden = [==[
local terminal = "com.superlogical.terminal"

local function run_hidden(command)
  local session = (assert(rex.call("session.list")).sessions or {})[1]
  local id = (session or assert(rex.call("session.create"))).session_id
  assert(rex.call("session.attach", { session_id = id }))
  local block_id = assert(rex.call("session.new_block", {
    session_id = id,
    flavor = terminal .. ".shell",
    options = {
      shell = "none",
      exit = { on_completion = false },
      command = { "/bin/sh", "-c", command .. "\necho end-of-output" },
    },
  })).block_id
  local output
  repeat
    rex.sleep(0.05)
    output = assert(rex.block.call(terminal, "format", {
      session_id = id, block_id = block_id, unwrap = true,
    })).content:match("^(.-)end%-of%-output")
  until output
  rex.call("block.close", { session_id = id, block_id = block_id })
  if not session then rex.call("session.destroy", { session_id = id }) end
  return output
end
]==]

-- Opens a session with a shell in `folder` and shows it. `input` is typed into
-- the shell.
function M.open_session(host, label, folder, input)
  local created = M.on_server(host, [[return assert(rex.call("session.create", rex.args))]], {
    label = label,
    initial_windows = { {
      window_label = "shell",
      layout = rex.layout.block({
        flavor = "com.superlogical.terminal.shell",
        options = { cwd = folder, initial_input = input },
      }),
    } },
  })
  M.show_session(host, created.session_id)
end

-- Shows a session in the app, on the tab `window_id` if given. The app's
-- session.select only finds sessions on the server the request came from, so
-- this asks the session's own server, which knows the app by its label. Needs
-- Remote Control in the app's settings.
function M.show_session(host, session_id, window_id)
  local label = M.on_server("local", [[
    for _, c in ipairs(rex.call("client.list").clients) do
      if c.info and c.info.kind == "app" and c.principal.transport == "unix" then return c.info.label end
    end]])
  M.on_server(host, [[
    for _, c in ipairs(rex.call("client.list").clients) do
      if c.info and c.info.label == rex.args.label and c.connection_state == "connected" then
        assert(rex.call("client.perform", {
          client_id = c.client_id, action = "session.select", args = rex.args.target,
        }))
        return
      end
    end
    error("the session is ready, but the app is not connected to its machine", 0)]], {
    label = label,
    target = { session_id = session_id, window_id = window_id },
  })
end

return M
