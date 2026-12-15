#!/bin/sh
# Logs gh in to HOSTNAME with the token on stdin. Home Manager already makes
# gh the git credential helper for github.com, so git uses it too. The token
# goes to ~/.config/gh/hosts.yml (mode 0600): there is no keyring on the VM.
#
# Home Manager owns config.yml as a read-only store link, and `gh auth login`
# rewrites it on every save. So the login runs against a private copy of the
# config directory, and only the resulting hosts.yml is moved into place.
# Usage: github.sh HOSTNAME < token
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
