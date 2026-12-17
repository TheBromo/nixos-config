# Removes worktrees and branches that are already merged into the default
# branch, every night. Worktrees with uncommitted changes are always kept.
# `prune-worktrees --dry-run` shows what the next run would remove.
_: {
  flake.homeModules.pruneWorktrees =
    {
      config,
      lib,
      pkgs,
      ...
    }:
    let
      log = "${config.home.homeDirectory}/Library/Logs/prune-worktrees.log";
      pruneWorktrees = pkgs.writeShellApplication {
        name = "prune-worktrees";
        runtimeInputs = [
          pkgs.coreutils
          pkgs.git
          pkgs.worktrunk
        ];
        text = ''
          # One folder per repository. While the disk with the worktrees is not
          # connected there are none, so wt can't mistake them for deleted ones.
          shopt -s nullglob
          for folder in ${lib.escapeShellArg config.worktrees.directory}/*/; do
            repo="$HOME/Development/$(basename "$folder")"
            echo "== $(date '+%F %T') $repo"
            # Over HTTPS with gh's login, because SSH keys need Touch ID.
            GIT_TERMINAL_PROMPT=0 git -C "$repo" \
              -c url.https://github.com/.insteadOf=git@github.com: \
              fetch --quiet origin || echo "fetch failed, using the last known state"
            wt -C "$repo" step prune --foreground "$@" || echo "prune failed"
          done
        '';
      };
    in
    {
      home.packages = [ pruneWorktrees ];

      # If the Mac is asleep at that time, launchd runs the job when it wakes.
      launchd.agents.prune-worktrees = {
        enable = true;
        config = {
          ProgramArguments = [ (lib.getExe pruneWorktrees) ];
          StartCalendarInterval = [
            {
              Hour = 3;
              Minute = 45;
            }
          ];
          StandardOutPath = log;
          StandardErrorPath = log;
        };
      };

      # Logs to the journal: journalctl --user -u prune-worktrees
      systemd.user = {
        services.prune-worktrees = {
          Service = {
            Type = "oneshot";
            ExecStart = lib.getExe pruneWorktrees;
          };
        };
        timers.prune-worktrees = {
          Timer = {
            OnCalendar = "03:45";
            # Catch up after a boot if the machine was off at that time.
            Persistent = true;
          };
          Install.WantedBy = [ "timers.target" ];
        };
      };
    };
}
