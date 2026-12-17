{ self, ... }:
{
  flake.homeModules.rex =
    {
      config,
      lib,
      pkgs,
      ...
    }:
    let
      rexBin = "${config.home.homeDirectory}/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex";
      branchLabelScript = pkgs.replaceVars ./branch-label.lua {
        git = lib.getExe pkgs.git;
        worktrees = config.worktrees.directory;
      };
      rexNavigator = pkgs.fetchFromGitHub {
        owner = "baggiponte";
        repo = "rex-navigator.nvim";
        rev = "f119e181a27030efda5a167e46fb58de4201ccbe"; # v0.1.1
        hash = "sha256-P+4IDFWcKsQe/UGX/eZqBAjQaodAtI7gqwHwYA4Xu+E=";
      };
      # Shared by the two actions below.
      machines = pkgs.replaceVars ./machines.lua {
        inherit rexBin;
        localServer = "unix://${config.home.homeDirectory}/Library/Application%20Support/rex/server.sock";
      };
      newWorktree = pkgs.replaceVars ./new-worktree.lua { inherit machines; };
      openFolder = pkgs.replaceVars ./open-folder.lua { inherit machines; };
      darkThemeId = (builtins.head (lib.importJSON ./themes.json)).id;

      # Every setting Rex's settings UI writes to com.superlogical.rex.
      # Machine-local state (window frames, updater, client label, sync
      # records, cached socket route, focus and activity history, keyboard
      # layout at launch, one-time migration flags) stays out.
      rexSettings = {
        "Workspace.darkThemeID" = darkThemeId;
        "Workspace.lightThemeID" = "merino-light";
        "Workspace.interfaceStyle" = "useTheme";
        "Workspace.appIcon" = "default";
        "Workspace.animationStyle" = "natural";
        "Workspace.activityGrouping" = "priority";
        "Workspace.notificationPosition" = "top-right";
        "Workspace.sshAgentChoice" = "1password";
        "Workspace.experiments.usesNewQuickSwitcher" = false;
        "Workspace.paneDensity" = "comfortable";
        "Workspace.inactivePaneFadeMode" = "both";
        "Workspace.usesPaneGlass" = false;
        "Workspace.usesStandardInactiveWindowPaneStyles" = true;
        "Workspace.sidebarPosition" = "right";
        "Workspace.shellIconTheme" = "themed";
        "Workspace.tabStyle" = "horizontal";
        "Workspace.tabIconColorMode" = "always";
        "Workspace.tabIconTintMode" = "off";
        "Workspace.tabIconCount" = 2;
        "Workspace.tabsFillAvailableSpace" = false;
        "Workspace.terminalFontName" = "TX-02";
        "Workspace.terminalFontPointSize" = 13.0;
        "Workspace.terminalFallbackFontNames" = [ "TX-02" ];
        "Workspace.terminalCellHeightPercent" = 0.0;
        "Workspace.terminalCursorStyle" = "block";
        "Workspace.terminalCursorStyleForced" = false;
        "Workspace.terminalCursorRounded" = true;
        "Workspace.terminalCursorThickness" = 1.0;
        "Workspace.terminalCursorBlinkUsesCustomInterval" = false;
        "Workspace.terminalCursorBlinkIntervalMilliseconds" = 500;
        "Workspace.terminalSmoothCursorMovement" = false;
        "Workspace.cursorShadersEnabled" = false;
        "Workspace.cursorShader" = "blazeNoTrail";
        "Workspace.terminalBoldBrightColors" = "off";
        "Workspace.terminalSelectionRoundedCorners" = true;
        "Workspace.terminalSmoothScrolling" = true;
        "Workspace.terminalFontSmoothing" = false;
        "Workspace.terminalImproveTextContrast" = true;
        "Workspace.terminalUseThemePalette" = false;
        "Workspace.terminalUsesDisplayP3" = true;
        # branch-label.lua names sessions after the branch or folder instead.
        "rex.agents.names-sessions" = false;
        "rex.client.remoteControl" = true;
        "rex.developer-mode-enabled" = false;
        "rex.server.automatic-restart-enabled" = true;
        "rex.server.block-plugin-reload-enabled" = false;
        "rex.server.run-mode" = "bundled";
        "rex.server.tailnet-enabled" = true;
        "rex.server.web-client-origin-patterns" = [ "https://rex.superlogical.com" ];
      };

    in
    {
      imports = [ self.homeModules.rexAgentHooks ];

      xdg.configFile."rex/init.lua".source = pkgs.replaceVars ./init.lua {
        inherit rexNavigator newWorktree openFolder;
      };

      launchd.agents.rex-branch-label = {
        enable = true;
        config = {
          ProgramArguments = [
            rexBin
            "do"
            "--autostart=false"
            "${branchLabelScript}"
            "--all"
          ];
          RunAtLoad = true;
          # Restarts the script when the Rex server is not up yet or restarts.
          KeepAlive = true;
          ThrottleInterval = 30;
          ProcessType = "Background";
        };
      };

      home.activation.writeRexSettings = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        ${self.lib.saveAsMacSettings rexSettings "com.superlogical.rex"}
        # Custom themes are raw plist data, which saveAsMacSettings cannot express.
        run /usr/bin/defaults write com.superlogical.rex Workspace.customThemes -data \
          "$(${lib.getExe pkgs.jq} -c . ${./themes.json} | /usr/bin/xxd -p | tr -d '\n')"
      '';
    };
}
