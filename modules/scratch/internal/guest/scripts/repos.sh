#!/bin/sh
# Clones the repositories listed in ~/.config/scratch/repos that are not on
# the VM yet. Each line of that file is "PATH URL", with PATH relative to
# $HOME. A path that already exists is never touched, because it may hold
# work. So running the script again only retries the missing clones.
#
# git logs in through gh (see `scrat auth`). Without a token, private
# repositories fail to clone. The next `scrat up` or `scrat auth` tries them
# again.
#
# Usage: repos.sh
# Exits with status 3 when one or more clones failed.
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
  # Clone into a temporary name first, so a failed clone never leaves a
  # half-finished directory at the real path.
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
