-- "New Worktree…": asks for a machine, a repository and a branch name, then
-- opens a session there whose shell creates the worktree with worktrunk (wt).
local machines = dofile("@machines@")

rex.action({
  name = "new_worktree",
  title = "Git: New Worktree…",
  keywords = "worktree branch repository host machine wt",
  run = function()
    local host = machines.pick_host("New worktree: machine")
    if not host then return end

    -- Linked worktrees have a .git file instead of a folder, so the trailing
    -- slash leaves them out.
    local listing = machines.on_server(host, machines.run_hidden
      .. [[return run_hidden('ls -1d "$HOME"/Development/*/.git/ | cat')]])
    local items = {}
    for path, name in listing:gmatch("(/[^\r\n]*/([^/\r\n]+))/%.git/") do
      items[#items + 1] = { id = path, title = name, subtitle = path, icon = "folder" }
    end
    local repo = rex.ui.pick({
      title = "New worktree: repository",
      placeholder = "Filter repositories",
      items = items,
    })
    if not repo then return end

    local repo_name = repo:match("[^/]+$")
    local branch = rex.ui.input({
      title = "New worktree in " .. repo_name,
      placeholder = "fix/error-popup",
      confirm = "Create worktree",
    })
    if not branch then return end
    machines.open_session(host, ("%s [%s]"):format(repo_name, branch), repo,
      "wt switch --create " .. branch .. "\r")
  end,
})

rex.bind("alt+cmd+g", "new_worktree")
