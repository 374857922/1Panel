#!/bin/sh
# Local operator only. Never disable SELinux, install a policy, change labels,
# or print potentially sensitive audit records automatically.
set -eu
if ! command -v getenforce >/dev/null 2>&1; then
    echo "SELinux mode unknown (getenforce not installed)."
    exit 0
fi
mode=$(getenforce)
printf 'SELinux mode: %s\n' "$mode"
if command -v systemctl >/dev/null 2>&1; then
    systemctl show fleet-agent.service --property=ActiveState,SubState,Result --no-pager || :
fi
for item in /usr/local/sbin/fleet-agent /etc/1panel/fleet-agent /etc/1panel/agent.sock; do
    [ -e "$item" ] || continue
    ls -Zd "$item" || :
    if command -v matchpathcon >/dev/null 2>&1; then
        matchpathcon -V "$item" || echo "Review policy and expected labels; no relabel applied."
    fi
done
if [ "$mode" = Enforcing ]; then
    echo "Keep enforcing enabled. Review relevant AVCs locally: ausearch -m AVC,USER_AVC -ts recent"
    echo "Do not blindly use audit2allow; establish the specific denied operation first."
fi
