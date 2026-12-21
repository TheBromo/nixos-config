# The development environment for disposable scratch VMs. It holds only the
# shared terminal environment plus headless browsers for the agents: no GUI
# apps and nothing from the git-crypt encrypted secrets/ folder. That way a VM
# can be set up from a plain checkout of this repository.
#
# The account name is not fixed. In a project that enforces OS Login, Google
# assigns its own Linux user names instead of "manuel" (see
# modules/hosts/scratch/default.nix).
{ self, inputs, ... }:
{
  flake.homeModules.scratchConfiguration =
    {
      config,
      lib,
      pkgs,
      ...
    }:
    let
      # Repositories that `scrat up` clones into $HOME, as "path in $HOME" =
      # "URL". Private ones need a GitHub token first (see `scrat auth`). A
      # checkout that already exists is never touched. The Neovim config is
      # not listed here: homeModules.nvimConfig clones it to ~/.config/nvim.
      repos = {
        "Development/chipmind" = "https://github.com/chipmind/chipmind";
        "Development/nixos-config" = "https://github.com/thebromo/nixos-config.git";
      };
    in
    {
      nixpkgs.config.allowUnfree = true;

      imports = [
        # Commits are not signed: the signing key stays in the
        # workstation's 1Password.
        (self.lib.gitModule { signing = false; })
        # No user-level nix.conf. The VM setup installs the binary caches
        # into the root-owned /etc/nix/nix.custom.conf instead, like
        # `make nix-conf` on the Mac.
        (self.lib.nixSettingsModule { trustedUser = false; })
        self.homeModules.headless
        self.homeModules.pruneWorktrees
        # Rex for Linux: the CLI plus a personal Rex server that runs as a
        # systemd user service. The workstation's homeModules.rex only works
        # on macOS.
        inputs.rex.homeManagerModules.default
      ];

      # The Docker command line tools, with buildx and compose. The daemon
      # itself runs as root: the VM setup runs dockerd from the same nixpkgs
      # as a system service and adds the account to the docker group.
      home.packages = [
        pkgs.docker-client
        # Chipmind's VS Code panel starts it on the host.
        pkgs.openvscode-server
        # Only usable headless: the VM has no display.
        pkgs.firefox
        # Ubuntu's server image has no fonts, and without any Chromium draws
        # no text at all.
        pkgs.liberation_ttf
        pkgs.noto-fonts
        pkgs.noto-fonts-color-emoji
      ];

      # The VM has neither a display nor an installed Chrome, so the agents'
      # browser tool runs this Chromium headless. Chromium's sandbox is off:
      # Ubuntu's AppArmor blocks the user namespaces it needs for programs in
      # the Nix store.
      custom.chromeDevtools.command = [
        "--headless"
        "--chromeArg=--no-sandbox"
        "--executablePath"
        (lib.getExe pkgs.chromium)
      ];

      fonts.fontconfig.enable = true;
      # Ubuntu's server image has no /etc/fonts either. Without the default
      # rules, "sans-serif" resolves to whatever font comes first.
      home.sessionVariables.FONTCONFIG_FILE = "${pkgs.fontconfig.out}/etc/fonts/fonts.conf";

      # The repository list read by the VM's clone script: one "PATH URL"
      # per line, with PATH relative to $HOME.
      xdg.configFile."scratch/repos".text = lib.concatStrings (
        lib.mapAttrsToList (path: url: "${path} ${url}\n") repos
      );

      # Rex's license does not allow redistributing it. So it uses the same
      # switch as claude-code, and CI builds the profile for the public cache
      # without it.
      programs.rex.enable = config.custom.nonRedistributable.enable;
      # The server starts at boot and keeps running after logout because
      # the VM setup turns on systemd lingering for the account. That needs
      # root, so Home Manager cannot do it.
      services.rex.enable = config.custom.nonRedistributable.enable;
      # Home Manager must manage ~/.ssh/config so that programs.rex can add
      # its TERM fallback to it.
      programs.ssh = {
        enable = true;
        enableDefaultConfig = false;
      };

      home = {
        username = lib.mkDefault "manuel";
        homeDirectory = lib.mkDefault "/home/manuel";
        stateVersion = "24.11";
      };

      programs.home-manager.enable = true;

      # Settings for Nix on a non-NixOS Linux (here Ubuntu). This adds the
      # Nix profiles to PATH and XDG_DATA_DIRS through hm-session-vars.sh.
      targets.genericLinux = {
        enable = true;
        # The VM has no display, so skip the Mesa graphics drivers and the
        # root setup script they need.
        gpu.enable = false;
      };

      # A command run over SSH without a terminal (`ssh host cmd`) starts
      # `bash -c`, which reads only ~/.bashrc. Home Manager's .bashrc stops
      # early for such shells, before it loads anything. bashrcExtra goes at
      # the very top, so these commands still get the profile's environment.
      # This matters for OS Login accounts, whose login shell cannot be
      # changed to zsh.
      programs.bash.bashrcExtra = lib.mkBefore ''
        . "$HOME/.nix-profile/etc/profile.d/hm-session-vars.sh"
      '';
    };
}
