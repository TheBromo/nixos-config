#!/bin/sh
# Checks that the VM is ready to use: the expected tools are on PATH, Docker
# answers without sudo, and the deployed snapshot is the current one. It runs
# as a plain SSH command without a terminal, so it sees the same environment
# such commands get from the login shell. On success it writes ID to
# ~/.local/state/scratch/ready. Running it again only repeats the checks.
#
# Usage: verify.sh ID MODE
#   ID    the snapshot that should be deployed
#   MODE  how the account was created: "metadata" (from a public key in
#         instance metadata) or "oslogin" (an OS Login account)
set -eu
id=$1
mode=$2
for tool in nix zsh nvim git rg jq gh go cargo node uv kubectl tofu gcloud claude codex opencode home-manager docker; do
  command -v "$tool" >/dev/null || { echo "missing: $tool" >&2; exit 1; }
done
# Metadata accounts must have zsh as their login shell (see shell.sh). OS
# Login accounts keep bash, and their ~/.bashrc loads the profile instead.
if [ "$mode" = metadata ]; then
  case "$SHELL" in */zsh) ;; *)
    echo "login shell is $SHELL, not zsh" >&2
    exit 1
    ;;
  esac
fi
# Run docker through the systemd user manager, like the Rex server's terminals.
# This SSH connection is newer than the manager, so it can have the docker group
# when the manager does not (see docker.sh).
systemd-run --user --quiet --wait --pipe "$(command -v docker)" version --format 'docker {{.Server.Version}}' || { echo "the Docker daemon is not reachable" >&2; exit 1; }
docker buildx version >/dev/null
docker compose version >/dev/null
nix --version
# --clean skips the user's Neovim configuration. This only checks that the
# program starts. The first start with the configuration installs and
# compiles plugins, which takes much longer.
timeout 60 nvim --clean --headless +qa
test "$(readlink -f "$HOME/.local/share/scratch/source/current")" = "$HOME/.local/share/scratch/source/$id"
mkdir -p "$HOME/.local/state/scratch"
printf '%s\n' "$id" >"$HOME/.local/state/scratch/ready"
echo "ready: $id"
