# The terminal environment every host shares: shell, development tools,
# languages, cloud and Kubernetes tools, Neovim, worktrees and the CLI agents.
#
# Nothing here needs a display, a font or the git-crypt key, so a machine
# without a display (see modules/hosts/scratch) can import it on its own. Git
# identity and the Nix cache settings differ per host, so they stay in the host
# configurations. GUI apps, fonts and keyboard settings stay there too.
{ self, ... }:
{
  flake.homeModules.headless = _: {
    imports = [
      self.homeModules.nonRedistributable
      self.homeModules.chromeDevtools
      self.homeModules.devtools
      self.homeModules.console
      self.homeModules.kubernetes
      self.homeModules.node
      self.homeModules.go
      self.homeModules.starship
      self.homeModules.atuin
      self.homeModules.direnv
      self.homeModules.bat
      self.homeModules.wt
      self.homeModules.terraform
      self.homeModules.info
      self.homeModules.dvt
      self.homeModules.dvd
      self.homeModules.nvimConfig
      self.homeModules.claude
      self.homeModules.codex
      self.homeModules.opencode
      self.homeModules.pi
    ];
  };
}
