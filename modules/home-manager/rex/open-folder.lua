-- "Open Folder…": asks for a machine and one of its project folders or
-- worktrees, then shows the tab that is in that folder, or opens a session there.
local machines = dofile("@machines@")

-- The folders in ~/Development, the Neovim config and every worktree
-- (<root>/<repo>/<name>). The worktree root comes from that machine's own wt
-- config; older worktrees are in ~/Development/Worktrees. A worktree also gets
-- its branch, read from git's files because the server's PATH may lack git.
--
-- A folder's tab is found by where its terminals are, because labels change and
-- repeat. A terminal right in the folder beats one further down, and the focused
-- pane beats the others.
local list_folders = machines.run_hidden .. [==[
local folders = {}
for path, branch in run_hidden([[
  roots=$({
    echo "$HOME/Development/Worktrees"
    sed -n 's|^worktree-path = "\(/.*\)/{{ repo }}.*|\1|p' "$HOME/.config/worktrunk/config.toml"
  } | sort -u)
  ls -1d "$HOME"/Development/*/ "$HOME/.config/nvim/" $(printf '%s/*/*/ ' $roots) 2>/dev/null |
    grep -v '/Development/Worktrees/$' |
    while read -r folder; do
      head=$(sed -n 's|^gitdir: ||p' "$folder.git" 2>/dev/null)/HEAD
      echo "$folder:$(sed -n 's|^ref: refs/heads/||p' "$head" 2>/dev/null)"
    done]]):gmatch("(/[^\r\n:]+)/:([^\r\n]*)") do
  folders[#folders + 1] = { path = path, branch = branch, score = 0 }
end

for _, session in ipairs(rex.call("session.list").sessions or {}) do
  local id = session.session_id
  local view = assert(rex.call("session.attach", { session_id = id })).view
  for _, window in ipairs(view.windows or {}) do
    for _, layer in ipairs(window.layers) do
      for _, block in ipairs(layer.blocks) do
        local process = rex.block.call(terminal, "process", { session_id = id, block_id = block.block_id })
        local cwd = process and process.foreground and process.foreground.cwd or ""
        local focused = window.window_id == view.active_window_id and window.focused_block_id == block.block_id
        for _, folder in ipairs(folders) do
          local score = cwd == folder.path and 3 or cwd:find(folder.path .. "/", 1, true) == 1 and 1 or 0
          if score > 0 and focused then score = score + 1 end
          if score > folder.score then
            folder.score, folder.session_id, folder.window_id = score, id, window.window_id
          end
        end
      end
    end
  end
end
return folders
]==]

local shells = { zsh = true, bash = true, sh = true, fish = true }

rex.action({
  name = "open_folder",
  title = "Open Folder…",
  keywords = "project folder worktree session switch host machine",
  run = function(ctx)
    -- ctrl+f belongs to the program in the pane, such as Neovim, unless that is
    -- a shell.
    if ctx.origin == "key" then
      local terminal = "com.superlogical.terminal"
      local process = rex.block.call(terminal, "process", {})
      if process and process.foreground and not shells[process.foreground.name] then
        rex.block.call(terminal, "write", { data = "\6" })
        return
      end
    end

    local host = machines.pick_host("Open folder: machine")
    if not host then return end

    -- Folders with a tab come first. A worktree is listed by its branch, so a
    -- pasted branch name such as feat/x finds the folder feat-x.
    local by_path, items, open = {}, {}, 0
    for _, folder in ipairs(machines.on_server(host, list_folders)) do
      local worktree = folder.path:match("/Worktrees/(.+)$")
      local branch = worktree and folder.branch ~= "" and worktree:match("^[^/]+/") .. folder.branch
      folder.title = worktree or folder.path:match("[^/]+$")
      by_path[folder.path] = folder
      if folder.session_id then open = open + 1 end
      table.insert(items, folder.session_id and open or #items + 1, {
        id = folder.path,
        title = branch or folder.title,
        subtitle = folder.path,
        icon = worktree and "branch" or "folder",
        detail = folder.session_id and "open" or nil,
      })
    end
    local folder = by_path[rex.ui.pick({ title = "Open folder", placeholder = "Filter folders", items = items })]
    if not folder then return end
    if folder.session_id then
      machines.show_session(host, folder.session_id, folder.window_id)
    else
      machines.open_session(host, folder.title, folder.path)
    end
  end,
})

rex.bind("ctrl+f", "open_folder")
