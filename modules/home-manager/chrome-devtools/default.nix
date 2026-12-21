# The command line of the Chrome DevTools MCP server, shared by the claude,
# codex and opencode modules. A host without a display or an installed Chrome
# appends its own flags (see modules/hosts/scratch).
{ ... }:
{
  flake.homeModules.chromeDevtools =
    { lib, pkgs, ... }:
    {
      options.custom.chromeDevtools.command = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        description = "Program and arguments that start the Chrome DevTools MCP server.";
      };

      config.custom.chromeDevtools.command = lib.mkBefore [
        (lib.getExe' pkgs.nodejs_26 "npx")
        "-y"
        "chrome-devtools-mcp@latest"
        "--isolated"
      ];
    };
}
