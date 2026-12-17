#!/bin/sh
# Logs the GitHub CLI (gh) in to HOSTNAME with the token read from stdin.
# Home Manager already sets gh as git's credential helper for github.com, so
# git uses the same token. The VM has no keyring, so the token is stored in
# ~/.config/gh/hosts.yml, readable only by the account (mode 0600).
# Running it again replaces the stored token.
#
# Home Manager manages config.yml as a read-only link into the Nix store, but
# `gh auth login` rewrites that file whenever it saves. So the login runs
# against a temporary copy of the config directory, and only the new
# hosts.yml is moved into place.
#
# Usage: github.sh HOSTNAME < token
#   HOSTNAME  the GitHub host, for example github.com
set -eu
host=$1
PATH="$HOME/.nix-profile/bin:$PATH"
dir="${XDG_CONFIG_HOME:-$HOME/.config}/gh"
mkdir -p "$dir"
work=$(mktemp -d "$dir/.login.XXXXXX")
trap 'rm -rf "$work"' EXIT
[ -e "$dir/config.yml" ] && cat "$dir/config.yml" >"$work/config.yml"
[ -e "$dir/hosts.yml" ] && cat "$dir/hosts.yml" >"$work/hosts.yml"
GH_CONFIG_DIR=$work gh auth login --hostname "$host" --git-protocol https --insecure-storage --with-token
chmod 600 "$work/hosts.yml"
mv -f "$work/hosts.yml" "$dir/hosts.yml"
gh auth status --hostname "$host"
