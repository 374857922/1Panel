#!/bin/sh
set -eu
if [ "$(id -u)" -ne 0 ]; then echo "Run as root." >&2; exit 1; fi
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"
fleet_require_systemd
BIN=/usr/local/sbin/fleet-agent
PREVIOUS=$BIN.previous
if [ ! -f "$PREVIOUS" ] || [ -L "$PREVIOUS" ] || [ ! -x "$PREVIOUS" ]; then
    echo "No valid previous Fleet Agent binary found." >&2
    exit 1
fi
fleet_check_binary "$PREVIOUS"
TMP=$BIN.rollback.$
trap 'rm -f "$TMP"' EXIT HUP INT TERM
install -o root -g root -m 0755 "$PREVIOUS" "$TMP"
mv -f "$TMP" "$BIN"
systemctl restart fleet-agent.service
systemctl --no-pager --full status fleet-agent.service
