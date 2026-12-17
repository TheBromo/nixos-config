# wsswitch: pick a project and switch the Rex app to its session.
#
# Lists the folders in ~/Development, every agent worktree and the Neovim
# config, and lets you pick one with fzf. Then it finds the Rex session for
# that project, creates it with a shell tab if there is none, and tells the
# connected Rex app to select it. With DIRECTORY, it skips the picker and
# uses that folder.
#
# The @...@ placeholders are filled in by Nix (see default.nix).
usage() {
  printf 'Usage: wsswitch [DIRECTORY]\n' >&2
}

rex_bin=@rex_bin@
rex_server=@rex_server@

# Always talk to this machine's own Rex server, even if the environment points
# the rex CLI at a remote one.
rex_local() {
  "$rex_bin" --server "$rex_server" "$@"
}

worktree_root=@worktree_root@
# Worktrees created under the old location stay there until their sessions
# are done, so list them too.
legacy_worktree_root=@legacy_worktree_root@
state_dir="${XDG_STATE_HOME:-$HOME/.local/state}/wsswitch"

# Prints the folders to choose from: the projects in ~/Development, every
# agent worktree (<root>/<repo>/<name>) and the Neovim config.
list_projects() {
  @find@ "$HOME/Development" -mindepth 1 -maxdepth 1 -type d ! -path "$worktree_root" ! -path "$legacy_worktree_root"
  if [[ -d "$worktree_root" ]]; then
    @find@ "$worktree_root" -mindepth 2 -maxdepth 2 -type d
  fi
  if [[ "$worktree_root" != "$legacy_worktree_root" && -d "$legacy_worktree_root" ]]; then
    @find@ "$legacy_worktree_root" -mindepth 2 -maxdepth 2 -type d
  fi
  printf '%s\n' "$HOME/.config/nvim"
}

# Prints the session label for a folder. Rex sessions do not report their
# folder, so the label is how a project's session is found. Worktree labels
# include the repository ("repo/name"), because names like "main" repeat
# across repositories.
session_label() {
  if [[ $1 == "$worktree_root"/*/* ]]; then
    printf '%s\n' "${1#"$worktree_root"/}"
  elif [[ $1 == "$legacy_worktree_root"/*/* ]]; then
    printf '%s\n' "${1#"$legacy_worktree_root"/}"
  else
    printf '%s\n' "${1##*/}"
  fi
}

# Prints the ID of the project's session. If there is none yet, it first
# creates one with a shell tab, in that folder.
open_session() {
  local selected
  local label
  local id_file
  local saved_id
  local session_id

  if [[ ! -d "$1" ]]; then
    printf "Error: '%s' is not a valid directory.\n" "$1" >&2
    return 1
  fi
  selected=$(@realpath@ "$1")
  label=$(session_label "$selected")
  # Rex's branch-label script (modules/home-manager/rex) renames worktree
  # sessions after their git branch, so the label alone is not reliable.
  # Remember each project's session ID in a file and fall back to the label
  # only when that ID is gone.
  id_file="$state_dir/${label//\//%}"
  saved_id=""
  [[ -r "$id_file" ]] && read -r saved_id < "$id_file"

  session_id=$(
    rex_local ls --json \
      | @jq@ -r --arg label "$label" --arg id "$saved_id" \
        '[.sessions[] | select(.session_id == $id)]
         + [.sessions[] | select(.label == $label)]
         | .[0].session_id // ""'
  )

  if [[ -z "$session_id" ]]; then
    session_id=$(
      rex_local new "$label" --cwd "$selected" --window shell --json \
        | @jq@ -er '.session_id'
    )
  fi

  mkdir -p "$state_dir"
  printf '%s\n' "$session_id" > "$id_file"
  printf '%s\n' "$session_id"
}

(( $# <= 1 )) || { usage; exit 2; }
# Find the Rex app connected to this server. Apps on other devices can
# connect too, so only consider an app connected through the local Unix
# socket. If a reconnect left more than one, use the newest.
client_id=$(
  rex_local client ls --json \
    | @jq@ -er '[.clients[] | select(
        .info.kind == "app" and .principal.transport == "unix"
        and .connection_state == "connected"
      )] | max_by(.connected_at) | .client_id // empty'
) || { printf 'Error: no local Rex app is connected.\n' >&2; exit 1; }

if (( $# == 1 )); then
  selected=$1
else
  selected=$(list_projects | @fzf@) || exit 0
fi
[[ -n "$selected" ]] || exit 0
session_id=$(open_session "$selected")
# Ask the app to show the session. The app accepts this only when Remote
# Control is on (Rex settings, under Rex Server). If it refuses, print a hint.
# This picker is a shell key binding rather than a Rex key action, because
# the app ignores all keys while a key action runs, so fzf could not work.
rex_local --client "$client_id" "do" session.select session_id="$session_id" \
  || printf "Session '%s' is ready; select it in Rex.\n" "$(session_label "$selected")" >&2
