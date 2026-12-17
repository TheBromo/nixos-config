{ self, ... }:
{
  flake.homeModules.codex =
    {
      config,
      pkgs,
      lib,
      ...
    }:
    let
      llmAgents = self.lib.llmAgents pkgs;
      home = config.home.homeDirectory;
      # Codex's default config folder (CODEX_HOME). Codex needs the paths
      # below to be absolute, so they are built from the home directory.
      codexHome = "${home}/.codex";
      # Kept out of the repo and the store; created by hand (see azure below).
      azureKeyFile = "${config.xdg.configHome}/azure-openai/api-key";
      baseSettings = {
        model = "gpt-6.1-sol";
        # Azure OpenAI (OpenAI v1-compatible), selected by the api profile
        # that codex_api uses; plain codex keeps the ChatGPT login.
        # Deployments: gpt-6-luna, gpt-6.1-terra, gpt-6.1-sol, gpt-6-astra.
        model_providers.azure = {
          name = "Azure OpenAI";
          base_url = "https://res-gpt61.services.ai.azure.com/openai/v1";
          wire_api = "responses";
          # A command, not env_key, so codex launched from GUI apps (T3)
          # finds the key without a login shell's environment.
          auth = {
            command = lib.getExe' pkgs.coreutils "cat";
            args = [ azureKeyFile ];
          };
        };
        model_reasoning_effort = "medium";
        approval_policy = "never";
        sandbox_mode = "danger-full-access";

        tool_output_token_limit = 25000;
        # Leave room for native compaction near the 272–273k context window.
        # Formula: 273000 - (tool_output_token_limit + 15000)
        # With tool_output_token_limit=25000 ⇒ 273000 - (25000 + 15000) = 233000
        model_auto_compact_token_limit = 233000;

        features = {
          ghost_commit = false;
          hooks = true;
          unified_exec = true;
          plugins = true;
          skills = true;
          shell_snapshot = true;
        };

        # Caveman is installed as skills plus AGENTS.md (see the caveman
        # module), not as a Codex plugin.
        marketplaces = {
          openai-bundled = {
            last_updated = "2026-04-24T14:32:32Z";
            source_type = "local";
            source = "${codexHome}/.tmp/bundled-marketplaces/openai-bundled";
          };
        };

        # Must be absolute.
        desktop.git-worktree-root = config.worktrees.directory;

        projects =
          lib.genAttrs
            [
              "${home}/Development"
              "${home}/Development/nixos-config"
              "${home}/Development/caveman"
              "${config.xdg.configHome}/nvim"
            ]
            (_: {
              trust_level = "trusted";
            });

        hooks.state = {
          "${codexHome}/hooks.json:session_start:0:0".trusted_hash =
            "sha256:bcf9397a6a66095da2fd157b8bf4949f51db7169f205a9b854c1fa9e27efcf92";
        };

        mcp_servers.swiss_caselaw = {
          enabled = true;
          url = "https://mcp.opencaselaw.ch/sse";
        };

        mcp_servers.chrome-devtools = {
          command = lib.getExe' pkgs.nodejs_26 "npx";
          args = [
            "-y"
            "chrome-devtools-mcp@latest"
            "--isolated"
          ];
          startup_timeout_sec = 60;
        };

        plugins = {
          "browser-use@openai-bundled".enabled = true;
        };
      };

      sharedMcpServers = lib.optionalAttrs config.programs.mcp.enable (
        lib.mapAttrs (
          name: server:
          lib.hm.mcp.transformMcpServer {
            inherit server;
            exclude = [
              "headers"
              "type"
            ];
            extraTransforms = [
              (
                transformed:
                transformed
                // lib.optionalAttrs (transformed.headers or { } != { }) {
                  http_headers = transformed.headers;
                }
              )
              lib.hm.mcp.addType
              (lib.hm.mcp.wrapEnvFilesCommand { inherit pkgs name; })
            ];
          }
        ) config.programs.mcp.servers
      );

      settings = baseSettings // {
        mcp_servers = sharedMcpServers // baseSettings.mcp_servers;
      };
      # Profile layered over config.toml by `codex --profile api` (profiles
      # v2: $CODEX_HOME/<name>.config.toml). Besides the provider it changes
      # the look, so an API-billed session can't pass for a subscription one:
      # a warmer syntax theme and the profile name in the status line.
      apiProfile = {
        model_provider = "azure";
        tui = {
          theme = "gruvbox-dark";
          status_line = [
            "profile"
            "model-with-reasoning"
            "context-remaining"
            "current-dir"
          ];
          status_line_use_colors = true;
        };
      };
      apiProfileFile = (pkgs.formats.toml { }).generate "codex-api.config.toml" apiProfile;
      # <harness>_api: runs codex against Azure OpenAI instead of the
      # subscription (claude has claude_api). Shares ~/.codex with codex.
      codexApi = pkgs.writeShellApplication {
        name = "codex_api";
        text = ''
          # --profile is rejected by non-runtime subcommands (app-server,
          # which T3 runs), so those get the provider override instead.
          if [[ "''${1:-}" == app-server ]]; then
            exec ${lib.getExe llmAgents.codex} -c model_provider='"azure"' "$@"
          fi
          exec ${lib.getExe llmAgents.codex} --profile api "$@"
        '';
      };
      configFile = (pkgs.formats.toml { }).generate "codex-config.toml" settings;
      installCodexConfig = pkgs.writeShellApplication {
        name = "install-codex-config";
        text = ''
          config_dir="''${CODEX_HOME:-$HOME/.codex}"
          config_path="$config_dir/config.toml"
          mkdir -p "$config_dir"

          temporary_file=$(mktemp "$config_dir/.config.toml.XXXXXX")
          trap 'rm -f -- "$temporary_file"' EXIT

          if [[ -e "$config_path" ]]; then
            # A top-level model_provider left over in the live config would
            # send plain codex to Azure too; only the api profile sets it.
            # The dollar-prefixed names below belong to yq, not the shell.
            # shellcheck disable=SC2016
            ${lib.getExe pkgs.yq-go} eval-all --input-format toml --output-format toml \
              '(select(fileIndex == 0) | del(.model_provider)) as $existing | select(fileIndex == 1) as $desired | ($existing * $desired) | .mcp_servers = $desired.mcp_servers | del(.marketplaces."caveman-repo") | del(.plugins."caveman@caveman-repo")' \
              "$config_path" ${lib.escapeShellArg configFile} > "$temporary_file"
          else
            ${lib.getExe' pkgs.coreutils "cp"} ${lib.escapeShellArg configFile} "$temporary_file"
          fi

          chmod 600 "$temporary_file"
          mv -f "$temporary_file" "$config_path"
          trap - EXIT

          # Copied, not linked: codex may write UI choices into the active profile.
          ${lib.getExe' pkgs.coreutils "install"} -m 600 ${lib.escapeShellArg apiProfileFile} "$config_dir/api.config.toml"
        '';
      };
      # The TUI attaches to a shared `app-server --managed-daemon` that
      # outlives upgrades. An old one keeps serving its own version's model
      # list (newer models are offered by client version), so stop any daemon
      # not started from the current codex; the next codex starts a new one.
      stopStaleCodexDaemon = pkgs.writeShellApplication {
        name = "stop-stale-codex-daemon";
        # Activation's PATH has no system ps. pkgs.ps is the platform's ps
        # (BSD on darwin, procps on Linux); both take -A -o.
        runtimeInputs = [ pkgs.ps ];
        text = ''
          current=${lib.escapeShellArg "${llmAgents.codex}/"}
          ps -A -o pid= -o args= | while read -r pid args; do
            case "$args" in
              /nix/store/*-codex-*" app-server "*--managed-daemon*) ;;
              *) continue ;;
            esac
            case "$args" in
              "$current"*) continue ;;
            esac
            echo "Stopping outdated codex app-server daemon (pid $pid): ''${args%% *}"
            kill "$pid" || true
          done
        '';
      };
    in
    {
      home = {
        # From llm-agents (prebuilt in cache.numtide.com) rather than nixpkgs,
        # whose from-source build fails on darwin in aws-lc-sys.
        packages = [
          llmAgents.codex
          codexApi
        ];
        activation = {
          installCodexConfig = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
            ${lib.getExe installCodexConfig}
          '';
          stopStaleCodexDaemon = lib.hm.dag.entryAfter [ "installPackages" ] ''
            run ${lib.getExe stopStaleCodexDaemon}
          '';
          installCodexSkills = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
            mkdir -p "$HOME/.codex/skills"
            rm -rf "$HOME/.codex/skills/cavecrew"
            cp -rf --no-preserve=mode ${self.lib.agentSkills pkgs}/. "$HOME/.codex/skills/"
          '';
        };
      };
    };
}
