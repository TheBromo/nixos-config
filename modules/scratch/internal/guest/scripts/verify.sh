#!/bin/sh
# Probes the environment as a noninteractive SSH command sees it (the login
# shell's environment, inherited by this sh), then records readiness for the
# deployed source.
# Usage: verify.sh ID MODE
set -eu
id=$1
mode=$2
for tool in nix zsh nvim git rg jq gh go cargo node uv kubectl tofu gcloud claude codex opencode home-manager docker; do
  command -v "$tool" >/dev/null || { echo "missing: $tool" >&2; exit 1; }
done
# OS Login accounts keep their bash login shell; ~/.bashrc loads the profile.
if [ "$mode" = metadata ]; then
  case "$SHELL" in */zsh) ;; *)
    echo "login shell is $SHELL, not zsh" >&2
    exit 1
    ;;
  esac
fi
# The account's docker group membership needs this new SSH connection.
docker version --format 'docker {{.Server.Version}}' || { echo "the Docker daemon is not reachable" >&2; exit 1; }
docker buildx version >/dev/null
docker compose version >/dev/null
nix --version
# --clean: the probe checks the binary, not the user's Neovim configuration,
# whose first start installs and compiles plugins.
timeout 60 nvim --clean --headless +qa
test "$(readlink -f "$HOME/.local/share/scratch/source/current")" = "$HOME/.local/share/scratch/source/$id"
mkdir -p "$HOME/.local/state/scratch"
printf '%s\n' "$id" >"$HOME/.local/state/scratch/ready"
echo "ready: $id"
