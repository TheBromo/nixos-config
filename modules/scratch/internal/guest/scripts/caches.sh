#!/usr/bin/env bash
# Installs the repository's binary cache settings as the root-owned file
# /etc/nix/nix.custom.conf and restarts the Nix daemon. The daemon ignores
# caches set by an ordinary user but trusts a file that root owns, so the
# account does not need to be a trusted Nix user. This is the same setup as
# `make nix-conf` on a workstation (see modules/home-manager/nix-settings).
# If the file is already current, the script stops without changing anything.
#
# Usage: caches.sh ID
#   ID  the source snapshot, unpacked by source.sh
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
