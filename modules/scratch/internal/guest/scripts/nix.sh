#!/usr/bin/env bash
# Installs the pinned multi-user Nix. Runs as the development user, who has
# passwordless sudo; the upstream installer refuses to run as root.
# Usage: nix.sh VERSION SHA256
set -euo pipefail
version=$1
sha256=$2

if [ -x /nix/var/nix/profiles/default/bin/nix ]; then
  sudo systemctl enable --now nix-daemon.socket >/dev/null
  echo "nix already installed: $(/nix/var/nix/profiles/default/bin/nix --version)"
  exit 0
fi

# An interrupted install leaves /nix and the shell rc backups behind, and the
# installer refuses to run over either.
for rc in /etc/bash.bashrc /etc/bashrc /etc/profile.d/nix.sh /etc/zshrc /etc/zsh/zshrc; do
  if [ -e "$rc.backup-before-nix" ]; then
    sudo mv -f "$rc.backup-before-nix" "$rc"
  fi
done
sudo systemctl stop nix-daemon.socket nix-daemon.service 2>/dev/null || true
sudo rm -rf /nix /etc/nix /etc/systemd/system/nix-daemon.service /etc/systemd/system/nix-daemon.socket

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tarball="nix-$version-x86_64-linux.tar.xz"
curl -fsSL --retry 5 --retry-connrefused -o "$work/$tarball" \
  "https://releases.nixos.org/nix/nix-$version/$tarball"
echo "$sha256  $work/$tarball" | sha256sum -c -
tar -xJf "$work/$tarball" -C "$work"

# The caches arrive later as the root-owned /etc/nix/nix.custom.conf, like
# `make nix-conf` on the workstation. `!include` tolerates its absence.
cat >"$work/extra.conf" <<'CONF'
experimental-features = nix-command flakes
!include nix.custom.conf
CONF

"$work/nix-$version-x86_64-linux/install" --daemon --yes --no-channel-add \
  --nix-extra-conf-file "$work/extra.conf"
/nix/var/nix/profiles/default/bin/nix --version
