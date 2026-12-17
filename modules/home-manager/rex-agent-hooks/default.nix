# Puts Rex's SessionStart hook first in the Claude Code and Codex settings
# after their own activation steps wrote them.
_: {
  flake.homeModules.rexAgentHooks =
    { lib, pkgs, ... }:
    let
      installRexAgentHooks = pkgs.writeShellApplication {
        name = "install-rex-agent-hooks";
        runtimeInputs = [
          pkgs.coreutils
          pkgs.jq
        ];
        text = builtins.readFile ./install-rex-agent-hooks.sh;
      };
    in
    {
      home.activation.installRexAgentHooks =
        lib.hm.dag.entryAfter
          [
            "installClaudeSettings"
            "installCodexConfig"
          ]
          ''
            ${lib.getExe installRexAgentHooks}
          '';
    };
}
