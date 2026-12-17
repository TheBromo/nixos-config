{ self, ... }:
{
  flake.homeModules.manuelDarwinConfiguration =
    {
      config,
      pkgs,
      lib,
      ...
    }:
    {
      nixpkgs.config.allowUnfree = true;

      imports = [
        (self.lib.gitModule { })
        # Determinate Nix, user not in trusted-users: the caches live in
        # /etc/nix/nix.custom.conf via `make nix-conf` instead.
        (self.lib.nixSettingsModule { trustedUser = false; })
        self.homeModules.headless
        self.homeModules.darwinTools
        self.homeModules.gitCrypt
        self.homeModules.pruneWorktrees
        self.homeModules.tmux
        self.homeModules.antigravity
        self.homeModules.rex
        self.homeModules.t3code
        (self.lib.ghosttyModule { isDarwin = true; })
        self.homeModules.TX-02
        self.homeModules.zedCyberdream
        self.homeModules.timewarrior
        self.homeModules.scrat
      ];

      home = {
        username = "manuel";
        homeDirectory = "/Users/manuel";
        stateVersion = "24.11";
        sessionVariables = {
          CC = "/usr/bin/cc";
          SHELL = lib.getExe pkgs.zsh;
        };
        # One build-dir for every checkout and worktree, so a new worktree reuses the
        # compiled dependencies instead of building them all again. Each worktree's
        # own crates get their own hashes there, and the final binaries still land in
        # that worktree's target/. sccache can't do this: its cache key includes the
        # absolute target/ path, which is different in every worktree.
        # Builds running at the same time wait on the build-dir lock, and `cargo
        # clean` in any checkout empties the build-dir for all of them.
        file.".cargo/config.toml".text = ''
          [build]
          build-dir = "${config.home.homeDirectory}/.cache/cargo-build"

          [target.aarch64-apple-darwin]
          linker = "/usr/bin/cc"
        '';
      };

      programs.home-manager.enable = true;

      # How scrat reads the GitHub token it gives to VMs (in `scrat up` and
      # `scrat auth`): from 1Password.
      programs.zsh.sessionVariables.SCRATCH_GITHUB_TOKEN_COMMAND = "op read op://Personal/scratch-github/credential";
      # How scrat reads the API keys for claude_api and codex_api on VMs: the
      # AWS access key ID, the AWS secret access key and the Azure OpenAI key.
      programs.zsh.sessionVariables.SCRATCH_AGENT_KEYS_COMMAND = lib.concatStringsSep " && " [
        "op read op://Personal/scratch-aws/username"
        "op read op://Personal/scratch-aws/credential"
        "op read op://Personal/scratch-azure-openai/credential"
      ];
      # The 1Password vault for VM SSH keys. Keeping the keys there lets both
      # Macs reach a VM (see `scrat attach`). The 1Password SSH agent offers
      # keys from the Personal vault by default.
      programs.zsh.sessionVariables.SCRATCH_SSH_VAULT = "Personal";

      worktrees.directory = lib.mkDefault "/Volumes/Development/Worktrees";

      # Use the installer-managed Determinate client for this user's profiles.
      launchd.agents.nix-gc = {
        enable = true;
        config = {
          ProgramArguments = [
            "/nix/var/nix/profiles/default/bin/nix-collect-garbage"
            "--delete-older-than"
            "14d"
          ];
          StartCalendarInterval = [
            {
              Hour = 3;
              Minute = 15;
            }
          ];
          StandardOutPath = "${config.home.homeDirectory}/Library/Logs/nix-gc.log";
          StandardErrorPath = "${config.home.homeDirectory}/Library/Logs/nix-gc.log";
        };
      };
    };
}
