#!/usr/bin/env bash
# Installs a pinned release of multi-user Nix, with flakes turned on. The
# download is checked against SHA256 before it runs. If Nix is already
# installed, the script only makes sure the daemon is enabled and stops.
#
# It runs as the development account, which has passwordless sudo, because
# the official installer refuses to run as root.
#
# Usage: nix.sh VERSION SHA256
#   VERSION  the Nix release, for example 2.35.6
#   SHA256   the expected checksum of the release tarball
set -euo pipefail
version=$1
sha256=$2

if [ -x /nix/var/nix/profiles/default/bin/nix ]; then
  sudo systemctl enable --now nix-daemon.socket >/dev/null
  echo "nix already installed: $(/nix/var/nix/profiles/default/bin/nix --version)"
  exit 0
fi

# An interrupted install leaves /nix and backups of the shell startup files
# behind, and the installer refuses to run while either exists. Restore the
# backups and remove the partial install.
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

# The binary caches are added later by caches.sh, in the root-owned
# /etc/nix/nix.custom.conf (like `make nix-conf` on a workstation). Until then
# the file does not exist, which `!include` allows.
cat >"$work/extra.conf" <<'CONF'
experimental-features = nix-command flakes
!include nix.custom.conf
CONF

"$work/nix-$version-x86_64-linux/install" --daemon --yes --no-channel-add \
  --nix-extra-conf-file "$work/extra.conf"
/nix/var/nix/profiles/default/bin/nix --version
