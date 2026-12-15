#!/usr/bin/env bash
# Runs the Docker daemon from the deployed source's nixpkgs as a root system
# service, with the socket at /var/run/docker.sock (Chipmind mounts it into
# its containers), and puts the account in the docker group. Rootless Docker
# is no option: Ubuntu's AppArmor blocks user namespaces for binaries in the
# Nix store, and Chipmind needs privileged containers.
# The profile link under /nix/var/nix/profiles keeps dockerd from garbage
# collection; a new source with the same Docker changes nothing.
# Usage: docker.sh ID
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
sudo usermod --append --groups docker "$USER"
sudo systemctl enable --quiet docker.service
if [ "$changed" = 1 ]; then
  sudo systemctl restart docker.service
else
  sudo systemctl start docker.service
fi
sudo "$profile/bin/docker" version --format 'docker {{.Server.Version}}'
