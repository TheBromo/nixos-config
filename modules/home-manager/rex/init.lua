-- ctrl+h/j/k/l move between Rex panes, and between Neovim's windows while
-- Neovim runs in the pane. The other half is the same plugin in the Neovim
-- config (lua/plugins/rex_navigation.lua); keep both on the same version.
dofile("@rexNavigator@/rex/navigator.lua").setup({ wrap = false })

rex.action {
	name  = "new_branch",
	title = "Git: New Branch…",
	run   = function(ctx, args)
		local name, why = rex.ui.input {
			title       = "New branch",
			placeholder = "feature/…",
			value       = "feature/",
			confirm     = "Create branch",
		}
		if name == nil then return end

		-- Type the command at the focused terminal's prompt.
		rex.block.call("com.superlogical.terminal", "write", {
			data = "git switch -c " .. name .. "\r",
		})
	end,
}

rex.bind("alt+cmd+b", "new_branch")

-- alt+cmd+g: create a worktree on any machine.
dofile("@newWorktree@")

-- ctrl+f at a shell prompt: open a project folder or worktree on any machine.
dofile("@openFolder@")
