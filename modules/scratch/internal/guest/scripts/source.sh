#!/usr/bin/env bash
# Unpacks the source snapshot (a .tar.gz read from stdin) into
# ~/.local/share/scratch/source/ID and points the "current" link at it. It
# unpacks into a temporary directory first, so an interrupted upload never
# leaves a half-written snapshot behind. Running it again replaces the
# snapshot with the same content.
#
# Usage: source.sh ID < archive.tar.gz
#   ID  the snapshot ID (the commit, plus a content digest for --local)
set -euo pipefail
dir="$HOME/.local/share/scratch/source/$1"
rm -rf "$dir.partial"
mkdir -p "$dir.partial"
tar -xzf - -C "$dir.partial"
test -f "$dir.partial/flake.nix" -a -f "$dir.partial/flake.lock"
rm -rf "$dir"
mv "$dir.partial" "$dir"
ln -sfn "$dir" "$HOME/.local/share/scratch/source/current"
echo "source at $dir"
