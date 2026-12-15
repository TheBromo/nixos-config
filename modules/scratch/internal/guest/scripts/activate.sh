#!/usr/bin/env bash
# Builds the scratch Home Manager profile for this account and activates it.
# Usage: activate.sh ID
set -euo pipefail
# shellcheck source=/dev/null
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
export SCRATCH_SRC="$HOME/.local/share/scratch/source/$1"
export SCRATCH_USER="$USER" SCRATCH_HOME="$HOME"
# The ${...} below are Nix, not shell.
# shellcheck disable=SC2016
# --impure only for getFlake on a path and the account; the flake itself is
# evaluated from its own flake.lock.
out=$(nix build --no-link --print-out-paths --impure --expr '
  let
    env = builtins.getEnv;
    flake = builtins.getFlake "path:${env "SCRATCH_SRC"}";
  in
  (flake.lib.scratchHome {
    username = env "SCRATCH_USER";
    homeDirectory = env "SCRATCH_HOME";
  }).activationPackage
')
# Ubuntu's skeleton dotfiles would block activation; keep them as backups.
HOME_MANAGER_BACKUP_EXT=pre-scratch "$out/activate"
