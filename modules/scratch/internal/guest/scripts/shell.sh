#!/usr/bin/env bash
# Makes the profile's zsh the login shell, so noninteractive SSH commands get
# the Home Manager environment through ~/.zshenv.
set -euo pipefail
zsh="$HOME/.nix-profile/bin/zsh"
test -x "$zsh"
grep -qxF "$zsh" /etc/shells || echo "$zsh" | sudo tee -a /etc/shells >/dev/null
if [ "$(getent passwd "$USER" | cut -d: -f7)" != "$zsh" ]; then
  sudo chsh -s "$zsh" "$USER"
fi
