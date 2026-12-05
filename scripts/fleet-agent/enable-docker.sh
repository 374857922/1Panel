#!/bin/sh
set -eu
if [ "$(id -u)" -ne 0 ]; then
    echo "Run as root." >&2
    exit 1
fi
if [ ! -S /var/run/docker.sock ]; then
    echo "Docker socket is missing: /var/run/docker.sock" >&2
    exit 1
fi
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
OVERRIDE_DIR=/etc/systemd/system/fleet-agent.service.d
install -d -o root -g root -m 0755 "$OVERRIDE_DIR"
install -o root -g root -m 0644 "$SCRIPT_DIR/fleet-agent-docker-override.conf" "$OVERRIDE_DIR/10-docker.conf"
systemctl daemon-reload
systemctl restart fleet-agent.service
