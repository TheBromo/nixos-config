#!/usr/bin/env bash
# Unpacks the source archive from stdin into its own directory.
# Usage: source.sh ID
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
