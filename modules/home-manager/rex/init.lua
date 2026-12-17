-- ctrl+h/j/k/l move between Rex panes, and between Neovim's windows while
-- Neovim runs in the pane. The other half is the same plugin in the Neovim
-- config (lua/plugins/rex_navigation.lua); keep both on the same version.
dofile("@rexNavigator@/rex/navigator.lua").setup({ wrap = false })
