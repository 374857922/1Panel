#!/bin/sh
# Read-only local host diagnostics. No packages, network/firewall or SELinux
# settings are changed. Use a binary obtained through a verified channel.
set -eu
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$SCRIPT_DIR/platform.sh"
if [ "$#" -ne 1 ]; then echo "Usage: $0 /path/to/verified/fleet-agent" >&2; exit 2; fi
fleet_require_tools uname id od tr install chmod mkdir mktemp mv rm wc sha256sum
fleet_check_binary "$1"
case "$1" in /*) executable=$1;; *) executable="$(pwd)/$1";; esac
"$executable" platform
"$executable" environment
status=0
if fleet_require_systemd; then echo "PASS: systemd environment detected"; else status=1; fi
if [ "$(id -u)" -ne 0 ]; then echo "WARN: installation requires root"; status=1; fi
if [ -S /etc/1panel/agent.sock ]; then echo "PASS: native Agent socket exists"; else echo "FAIL: start native 1Panel Agent first"; status=1; fi
if [ -S /var/run/docker.sock ]; then echo "INFO: Docker socket exists (direct Fleet access remains opt-in)"; else echo "INFO: Docker socket not detected"; fi
if command -v getenforce >/dev/null 2>&1; then
    echo "INFO: SELinux mode: $(getenforce 2>/dev/null || echo unknown)"
    echo "INFO: keep enforcement enabled; investigate AVC denials before changing policy."
fi
exit "$status"
