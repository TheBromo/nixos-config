#!/usr/bin/env bash
# Builds the scratch Home Manager profile for this account from the uploaded
# source snapshot, then activates it. Running it again with the same ID
# activates the same profile again and changes nothing.
#
# Usage: activate.sh ID [TAILNET_NAME]
#   ID            the source snapshot, unpacked by source.sh
#   TAILNET_NAME  if given, the Rex server joins the tailnet under this name
set -euo pipefail
# shellcheck source=/dev/null
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
export SCRATCH_SRC="$HOME/.local/share/scratch/source/$1"
export SCRATCH_USER="$USER" SCRATCH_HOME="$HOME" SCRATCH_TAILNET_NAME="${2:-}"
# The ${...} below are Nix, not shell.
# shellcheck disable=SC2016
# --impure is needed only to read the source path, the account and the tailnet
# name from the environment. The flake itself still uses the versions pinned
# in its flake.lock.
out=$(nix build --no-link --print-out-paths --impure --expr '
  let
    env = builtins.getEnv;
    flake = builtins.getFlake "path:${env "SCRATCH_SRC"}";
    tailnetName = env "SCRATCH_TAILNET_NAME";
  in
  (flake.lib.scratchHome {
    username = env "SCRATCH_USER";
    homeDirectory = env "SCRATCH_HOME";
    tailnetName = if tailnetName == "" then null else tailnetName;
  }).activationPackage
')
# Ubuntu creates default dotfiles (such as ~/.bashrc) for new accounts.
# Home Manager refuses to overwrite them, so move them aside as *.pre-scratch.
HOME_MANAGER_BACKUP_EXT=pre-scratch "$out/activate"
