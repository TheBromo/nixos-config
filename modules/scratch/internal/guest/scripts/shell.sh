#!/usr/bin/env bash
# Makes the Home Manager profile's zsh the account's login shell. Commands
# run over SSH without a terminal then still get the profile's environment,
# because zsh reads ~/.zshenv for every shell. Running it again changes
# nothing.
#
# Usage: shell.sh
set -euo pipefail
zsh="$HOME/.nix-profile/bin/zsh"
test -x "$zsh"
grep -qxF "$zsh" /etc/shells || echo "$zsh" | sudo tee -a /etc/shells >/dev/null
if [ "$(getent passwd "$USER" | cut -d: -f7)" != "$zsh" ]; then
  sudo chsh -s "$zsh" "$USER"
fi
