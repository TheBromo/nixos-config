# Headless development environment for disposable scratch VMs. Only the shared
# terminal environment: no GUI apps, no fonts and nothing from the git-crypt
# encrypted secrets/, so a VM can be set up from a plain checkout.
#
# The account is a parameter, because an OS Login project hands out its own
# POSIX user names instead of "manuel".
{ self, ... }:
{
  flake.homeModules.scratchConfiguration =
    { lib, ... }:
    {
      nixpkgs.config.allowUnfree = true;

      imports = [
        # No signing: the signing key lives in the workstation's 1Password.
        (self.lib.gitModule { signing = false; })
        # The guest bootstrap installs the caches root-owned into
        # /etc/nix/nix.custom.conf, like `make nix-conf` on the Mac.
        (self.lib.nixSettingsModule { trustedUser = false; })
        self.homeModules.headless
      ];

      home = {
        username = lib.mkDefault "manuel";
        homeDirectory = lib.mkDefault "/home/manuel";
        stateVersion = "24.11";
      };

      programs.home-manager.enable = true;

      # Ubuntu with multi-user Nix: puts the Nix profiles on PATH and
      # XDG_DATA_DIRS through hm-session-vars.sh.
      targets.genericLinux = {
        enable = true;
        # Headless: no Mesa drivers and no root setup script for them.
        gpu.enable = false;
      };

      # Noninteractive SSH runs `bash -c` with only ~/.bashrc read, and Home
      # Manager's .bashrc stops before its interactive part. bashrcExtra comes
      # first, so commands get the profile even where the login shell cannot
      # be changed to zsh (OS Login accounts).
      programs.bash.bashrcExtra = lib.mkBefore ''
        . "$HOME/.nix-profile/etc/profile.d/hm-session-vars.sh"
      '';
    };
}
