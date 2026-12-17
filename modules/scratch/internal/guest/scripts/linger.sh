#!/usr/bin/env bash
# Turns on systemd "lingering" for the account. The account's systemd user
# services, including the Rex server, then start at boot and keep running
# when nobody is logged in. Running it again changes nothing.
#
# Usage: linger.sh
set -euo pipefail
sudo loginctl enable-linger "$USER"
test "$(loginctl show-user "$USER" --property=Linger --value)" = yes
