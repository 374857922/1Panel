#!/bin/sh
set -eu
umask 077

if [ "$(id -u)" -ne 0 ]; then
    echo "Run as root." >&2
    exit 1
fi
if [ "$#" -ne 2 ]; then
    echo "Usage: $0 /path/to/fleet-pairing.json VERIFIED_CA_SHA256_HEX" >&2
    exit 2
fi

PAIRING=$1
CA_FINGERPRINT=$2
case "$CA_FINGERPRINT" in
    *[!0-9a-fA-F]*|'')
        echo "CA fingerprint must be 64 hexadecimal characters." >&2
        exit 2
        ;;
esac
if [ "${#CA_FINGERPRINT}" -ne 64 ]; then
    echo "CA fingerprint must be 64 hexadecimal characters." >&2
    exit 2
fi
if [ ! -f "$PAIRING" ] || [ -L "$PAIRING" ]; then
    echo "Pairing file must be a regular, non-symlink file." >&2
    exit 1
fi
if [ "$(wc -c < "$PAIRING")" -gt 262144 ]; then
    echo "Pairing file is too large." >&2
    exit 1
fi
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"
fleet_require_tools uname id od tr install chmod mktemp rm wc sha256sum mv sleep
fleet_require_systemd

INSTALL_BIN=/usr/local/sbin/fleet-agent
CONFIG_DIR=/etc/1panel/fleet-agent
SERVICE_SOURCE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/fleet-agent.service
SERVICE_DEST=/etc/systemd/system/fleet-agent.service

if [ ! -x "$INSTALL_BIN" ] || [ ! -f "$CONFIG_DIR/agent-identity.json" ]; then
    echo "Run bootstrap.sh first; the target private key must already exist." >&2
    exit 1
fi
fleet_check_binary "$INSTALL_BIN"
if [ ! -S /etc/1panel/agent.sock ]; then
    echo "The local 1Panel Agent socket is missing: /etc/1panel/agent.sock" >&2
    echo "Install/start the 1Panel Agent before enabling the Fleet panel proxy." >&2
    exit 1
fi
if [ -e "$CONFIG_DIR/agent-pairing.json" ]; then
    echo "An Agent pairing already exists. Use activate.sh to retry service startup or rotate the certificate explicitly." >&2
    exit 1
fi
if [ ! -f "$SERVICE_SOURCE" ] || [ -L "$SERVICE_SOURCE" ] || [ ! -f "$SCRIPT_DIR/activate.sh" ]; then
    echo "Incomplete trusted installation package." >&2
    exit 1
fi
if [ -e "$SERVICE_DEST" ] || [ -L "$SERVICE_DEST" ]; then
    [ -f "$SERVICE_DEST" ] && [ ! -L "$SERVICE_DEST" ] && fleet_same_binary "$SERVICE_SOURCE" "$SERVICE_DEST" ||
        { echo "Existing service unit differs; review it before importing the pairing." >&2; exit 1; }
fi

install -d -o root -g root -m 0700 "$CONFIG_DIR"
TEMP_PAIRING=$(mktemp "$CONFIG_DIR/.pairing-import.XXXXXX")
trap 'rm -f "$TEMP_PAIRING"' EXIT HUP INT TERM
install -o root -g root -m 0600 "$PAIRING" "$TEMP_PAIRING"

"$INSTALL_BIN" -dir "$CONFIG_DIR" -ca-fingerprint "$CA_FINGERPRINT" install < "$TEMP_PAIRING"
rm -f "$TEMP_PAIRING"
trap - EXIT HUP INT TERM

sh "$SCRIPT_DIR/activate.sh"
