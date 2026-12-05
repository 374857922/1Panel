#!/bin/sh
set -eu
umask 077

if [ "$(id -u)" -ne 0 ]; then
    echo "Run as root." >&2
    exit 1
fi
if [ "$#" -ne 1 ]; then
    echo "Usage: $0 /path/to/fleet-agent-binary" >&2
    exit 2
fi

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"
fleet_require_tools uname id od tr install chmod mkdir mktemp mv rm sha256sum
fleet_require_systemd
SOURCE=$1
case "$SOURCE" in
    /*) ;;
    *) SOURCE="$(pwd)/$SOURCE" ;;
esac
if [ ! -f "$SOURCE" ] || [ ! -x "$SOURCE" ]; then
    echo "Fleet Agent binary is missing or not executable: $SOURCE" >&2
    exit 1
fi

fleet_check_binary "$SOURCE"
INSTALL_DIR=/usr/local/sbin
CONFIG_DIR=/etc/1panel/fleet-agent
INSTALL_BIN=$INSTALL_DIR/fleet-agent
mkdir -p "$INSTALL_DIR"
install -d -o root -g root -m 0700 "$CONFIG_DIR"
chmod 0700 "$CONFIG_DIR"

# Bootstrap is not an unsigned upgrade mechanism. Never replace an installed
# executable with different bytes; use the signed upgrade/rollback workflow.
if [ -e "$INSTALL_BIN" ] || [ -L "$INSTALL_BIN" ]; then
    fleet_check_binary "$INSTALL_BIN"
    fleet_same_binary "$SOURCE" "$INSTALL_BIN" || { echo "Fleet Agent already installed; use signed upgrade." >&2; exit 1; }
else
TMP_BIN=$(mktemp "$INSTALL_DIR/.fleet-agent.XXXXXX")
trap 'rm -f "$TMP_BIN"' EXIT HUP INT TERM
install -o root -g root -m 0755 "$SOURCE" "$TMP_BIN"
mv -f "$TMP_BIN" "$INSTALL_BIN"
fi

if [ -f "$CONFIG_DIR/agent-identity.json" ]; then
    COMMAND=csr
else
    COMMAND=init
fi

echo "Agent identity remains on this host in $CONFIG_DIR." >&2
echo "Copy the csr field from the JSON output into the Core Fleet enrollment form." >&2
exec "$INSTALL_BIN" -dir "$CONFIG_DIR" "$COMMAND"
