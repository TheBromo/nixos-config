#!/usr/bin/env bash
# Installs Docker from the snapshot's nixpkgs and runs its daemon as the root
# system service docker.service, with the socket at /var/run/docker.sock.
# It also adds the account to the docker group, so it can use Docker without
# sudo.
#
# Docker runs as root because Chipmind mounts the socket into its containers
# and starts privileged containers. Rootless Docker cannot do that, and
# Ubuntu's AppArmor blocks the user namespaces it would need for programs in
# the Nix store.
#
# Running it again is safe. The daemon restarts only when the Docker build or
# the service file changed. A new snapshot with the same Docker version
# changes nothing.
#
# Usage: docker.sh ID
#   ID  the source snapshot, unpacked by source.sh
set -euo pipefail
# shellcheck source=/dev/null
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
export SCRATCH_SRC="$HOME/.local/share/scratch/source/$1"
profile=/nix/var/nix/profiles/scratch-docker
# The ${...} below are Nix, not shell.
# shellcheck disable=SC2016
out=$(nix build --no-link --print-out-paths --impure --expr '
  (builtins.getFlake "path:${builtins.getEnv "SCRATCH_SRC"}")
    .inputs.nixpkgs.legacyPackages.${builtins.currentSystem}.docker.out
')
changed=0
# A Nix profile link under /nix/var/nix/profiles keeps this Docker build from
# being removed by garbage collection.
if [ "$(readlink -f "$profile" 2>/dev/null || true)" != "$out" ]; then
  sudo "$(command -v nix-store)" --realise "$out" --add-root "$profile" >/dev/null
  changed=1
fi
unit=$(mktemp)
trap 'rm -f "$unit"' EXIT
cat >"$unit" <<UNIT
# Installed by scratch (nixos-config): dockerd from $profile.
[Unit]
Description=Docker Application Container Engine (scratch, Nix)
After=network-online.target nss-lookup.target
Wants=network-online.target

[Service]
Type=notify
ExecStart=$profile/bin/dockerd --group docker
ExecReload=/bin/kill -s HUP \$MAINPID
Restart=always
RestartSec=2
TimeoutStartSec=0
LimitNOFILE=infinity
Delegate=yes
KillMode=process
OOMScoreAdjust=-500

[Install]
WantedBy=multi-user.target
UNIT
if ! cmp -s "$unit" /etc/systemd/system/docker.service; then
  sudo install -m 0644 "$unit" /etc/systemd/system/docker.service
  sudo systemctl daemon-reload
  changed=1
fi
sudo groupadd --force --system docker
if ! id -nG "$USER" | grep -qw docker; then
  sudo usermod --append --groups docker "$USER"
  # The account's systemd user manager keeps the groups it started with, and
  # the Rex server and its terminals inherit them. Rex is not installed yet, so
  # the restart ends no sessions.
  sudo systemctl restart "user@$(id -u).service"
fi
sudo systemctl enable --quiet docker.service
if [ "$changed" = 1 ]; then
  sudo systemctl restart docker.service
else
  sudo systemctl start docker.service
fi
sudo "$profile/bin/docker" version --format 'docker {{.Server.Version}}'
