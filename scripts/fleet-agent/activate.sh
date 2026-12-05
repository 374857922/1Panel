#!/bin/sh
# Recover service activation after pairing has been imported. Never replace
# identity/pairing files or silently overwrite an administrator's unit.
set -eu
umask 077
if [ "$(id -u)" -ne 0 ]; then echo "Run as root." >&2; exit 1; fi
if [ "$#" -ne 0 ]; then echo "Usage: $0" >&2; exit 2; fi
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"
fleet_require_tools uname od tr install sha256sum mktemp mv rm sleep
fleet_require_systemd
BIN=/usr/local/sbin/fleet-agent
CONFIG=/etc/1panel/fleet-agent
UNIT="$SCRIPT_DIR/fleet-agent.service"
DEST=/etc/systemd/system/fleet-agent.service
fleet_check_binary "$BIN"
[ -S /etc/1panel/agent.sock ] || { echo "Native 1Panel Agent socket missing." >&2; exit 1; }
[ -f "$UNIT" ] && [ ! -L "$UNIT" ] || { echo "Trusted service unit missing." >&2; exit 1; }
"$BIN" -dir "$CONFIG" check-pairing
if [ -e "$DEST" ] || [ -L "$DEST" ]; then
    [ -f "$DEST" ] && [ ! -L "$DEST" ] && fleet_same_binary "$UNIT" "$DEST" ||
        { echo "Existing service unit differs; review it manually before activation." >&2; exit 1; }
else
    temp=$(mktemp /etc/systemd/system/.fleet-agent.XXXXXX)
    trap 'rm -f "$temp"' EXIT HUP INT TERM
    install -o root -g root -m 0644 "$UNIT" "$temp"
    mv -f "$temp" "$DEST"
fi
systemctl daemon-reload
if ! systemctl enable --now fleet-agent.service; then
    echo "Pairing retained. Inspect journalctl -u fleet-agent.service; rerun activate.sh after repair." >&2
    exit 1
fi
sleep 2
if ! systemctl is-active --quiet fleet-agent.service; then
    echo "Service is not active. Pairing retained; inspect journalctl -u fleet-agent.service." >&2
    exit 1
fi
systemctl --no-pager --full status fleet-agent.service
echo "Service active; perform a Core mTLS connectivity probe to verify actual readiness."
