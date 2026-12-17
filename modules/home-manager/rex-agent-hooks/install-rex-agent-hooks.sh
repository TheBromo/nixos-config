# Puts Rex's SessionStart hook first in an agent's settings exactly once and
# keeps every other hook. The hook hands the agent its Rex pane and server.
# The entries match what Rex writes itself; session naming stays off because
# rex/branch-label.lua names sessions instead.
add_hook() {
  local path=$1
  local agent=$2
  local extra=$3
  local command="/bin/sh -c 'rex __internal session-start --agent $agent --feature-session-naming=false 2>/dev/null || true'"
  local temporary_file

  mkdir -p "${path%/*}"
  [[ -e "$path" ]] || printf '{}\n' > "$path"
  temporary_file=$(mktemp "$path.XXXXXX")
  jq --arg command "$command" --argjson extra "$extra" '
    .hooks.SessionStart = [
      { hooks: [{ type: "command", command: $command, timeout: 5 } + $extra] }
    ] + [
      (.hooks.SessionStart // [])[]
      | select(any(.hooks[]?; .command | contains("rex __internal session-start")) | not)
    ]
  ' "$path" > "$temporary_file"
  chmod 600 "$temporary_file"
  mv -f "$temporary_file" "$path"
}

add_hook "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json" claude '{}'
add_hook "${CODEX_HOME:-$HOME/.codex}/hooks.json" codex \
  '{"statusMessage": "Loading Rex terminal context"}'
