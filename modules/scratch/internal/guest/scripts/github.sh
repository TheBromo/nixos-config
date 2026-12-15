#!/bin/sh
# Logs gh in to HOSTNAME with the token on stdin. Home Manager already makes
# gh the git credential helper for github.com, so git uses it too. The token
# goes to ~/.config/gh/hosts.yml (mode 0600): there is no keyring on the VM.
# Usage: github.sh HOSTNAME < token
set -eu
host=$1
PATH="$HOME/.nix-profile/bin:$PATH"
gh auth login --hostname "$host" --git-protocol https --insecure-storage --with-token
gh auth status --hostname "$host"
