#!/usr/bin/env bash
# Installs the repository's binary caches root-owned, so the daemon trusts
# them without making the user a trusted user (see modules/home-manager/
# nix-settings).
# Usage: caches.sh ID
set -euo pipefail
# shellcheck source=/dev/null
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
src="$HOME/.local/share/scratch/source/$1"
conf=$(nix build --no-link --print-out-paths "path:$src#nixCustomConf")
if cmp -s "$conf" /etc/nix/nix.custom.conf; then
  echo "caches already configured"
  exit 0
fi
sudo install -m 0644 "$conf" /etc/nix/nix.custom.conf
sudo systemctl restart nix-daemon.service
nix config show substituters
