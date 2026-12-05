#!/bin/sh
set -eu
if [ "$(id -u)" -ne 0 ]; then echo "Run as root." >&2; exit 1; fi
BIN=/usr/local/sbin/fleet-agent
PREVIOUS=$BIN.previous
if [ ! -f "$PREVIOUS" ] || [ -L "$PREVIOUS" ] || [ ! -x "$PREVIOUS" ]; then
    echo "No valid previous Fleet Agent binary found." >&2
    exit 1
fi
TMP=$BIN.rollback.$$
trap 'rm -f "$TMP"' EXIT HUP INT TERM
install -o root -g root -m 0755 "$PREVIOUS" "$TMP"
mv -f "$TMP" "$BIN"
systemctl restart fleet-agent.service
systemctl --no-pager --full status fleet-agent.service
