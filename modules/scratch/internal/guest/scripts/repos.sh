#!/bin/sh
# Clones the repositories listed in ~/.config/scratch/repos ("PATH URL" per
# line, PATH relative to $HOME) that are not there yet. An existing path is
# never touched: it may hold work. git authenticates through gh (see
# `scratch auth`); without a token, private repositories fail and are retried
# by the next `scratch up`.
# Exits 3 when some clones failed.
set -eu
list="${XDG_CONFIG_HOME:-$HOME/.config}/scratch/repos"
[ -r "$list" ] || { echo "no $list"; exit 0; }
failed=0
while read -r path url; do
  [ -n "$path" ] || continue
  dest="$HOME/$path"
  if [ -e "$dest" ]; then
    echo "$path: exists, left alone"
    continue
  fi
  mkdir -p "$(dirname "$dest")"
  if GIT_TERMINAL_PROMPT=0 git clone --quiet "$url" "$dest.cloning"; then
    mv "$dest.cloning" "$dest"
    echo "$path: cloned $url"
  else
    rm -rf "$dest.cloning"
    echo "$path: could not clone $url" >&2
    failed=1
  fi
done <"$list"
[ "$failed" = 0 ] || exit 3
