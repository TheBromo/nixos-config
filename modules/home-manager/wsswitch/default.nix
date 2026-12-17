# wsswitch: a project picker bound to Ctrl+F in zsh and bash. It lists the
# folders in ~/Development and the agent worktrees, then opens or selects a
# Rex session for the chosen one on this machine's Rex server.
_: {
  flake.homeModules.wsswitch =
    {
      config,
      lib,
      pkgs,
      ...
    }:
    let
      # Replaces each @placeholder@ in the script with its value.
      renderShellScript =
        path: substitutions:
        builtins.replaceStrings (builtins.attrNames substitutions) (builtins.attrValues substitutions) (
          builtins.readFile path
        );
      # Where to find the local Rex server. On macOS that is the CLI and
      # socket bundled with the Rex app. On Linux (scratch VMs) it is the
      # `rex` on PATH and the socket of the systemd user service. The values
      # are shell expressions, expanded when the script runs.
      rex =
        if pkgs.stdenv.hostPlatform.isDarwin then
          {
            bin = ''"$HOME/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"'';
            server = ''"unix://$HOME/Library/Application%20Support/rex/server.sock"'';
          }
        else
          {
            bin = "rex";
            server = ''"unix://''${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/rex/server.sock"'';
          };
      wsswitch = pkgs.writeShellApplication {
        name = "wsswitch";
        text = renderShellScript ./wsswitch.sh {
          "@find@" = lib.getExe' pkgs.findutils "find";
          "@fzf@" = lib.getExe pkgs.fzf;
          "@jq@" = lib.getExe pkgs.jq;
          "@rex_bin@" = rex.bin;
          "@rex_server@" = rex.server;
          "@realpath@" = lib.getExe' pkgs.coreutils "realpath";
          "@worktree_root@" = lib.escapeShellArg config.worktrees.directory;
          "@legacy_worktree_root@" = lib.escapeShellArg "${config.home.homeDirectory}/Development/Worktrees";
        };
      };
    in
    {
      home.packages = [ wsswitch ];

      # Ctrl+F runs the picker. In zsh, the widget hides the prompt first
      # and redraws it afterwards.
      programs.zsh.initContent = lib.mkAfter ''
        function rex_ws_switch() {
          zle -I
          ${lib.getExe wsswitch}
          zle reset-prompt
        }

        zle -N rex_ws_switch
        bindkey '^F' rex_ws_switch
      '';

      programs.bash.initExtra = lib.mkAfter ''
        function rex_ws_switch() {
          ${lib.getExe wsswitch}
        }

        bind -x '"\C-f":rex_ws_switch'
      '';
    };
}
