_: {
  flake.homeModules.wsswitch =
    {
      config,
      lib,
      pkgs,
      ...
    }:
    let
      renderShellScript =
        path: substitutions:
        builtins.replaceStrings (builtins.attrNames substitutions) (builtins.attrValues substitutions) (
          builtins.readFile path
        );
      # The local Rex server: on macOS the Rex app's bundled CLI and socket,
      # on Linux (scratch VMs) the `rex` on PATH and the systemd user
      # service's socket. Shell expressions, expanded when the script runs.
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
