#!/usr/bin/env bash
# Keeps the account's systemd user manager, and with it the Rex server,
# running without a login session and starts it at boot.
set -euo pipefail
sudo loginctl enable-linger "$USER"
test "$(loginctl show-user "$USER" --property=Linger --value)" = yes
