#!/bin/sh
# Explicit, local administrator action. Never changes package sources,
# firewall, SELinux, or installs Docker automatically.
set -eu
mode=${1:---plan}
case "$mode" in --plan|--apply) ;; *) echo "Usage: $0 [--plan|--apply]" >&2; exit 2;; esac
[ "$#" -le 1 ] || exit 2
[ "$(uname -s)" = Linux ] || { echo "Linux required" >&2; exit 1; }
manager=
for candidate in apt-get dnf yum zypper; do
    if command -v "$candidate" >/dev/null 2>&1; then manager=$candidate; break; fi
done
[ -n "$manager" ] || { echo "No supported package manager; install prerequisites manually." >&2; exit 1; }
missing_core=0
for tool in uname id od tr install chmod mkdir mktemp mv rm wc sha256sum sleep; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        echo "Missing: $tool"
        missing_core=1
    fi
done
# Keep the package list fixed; package sources remain the host's configured
# repositories. RPM minimal images can provide coreutils-single.
set --
if [ "$missing_core" -eq 1 ]; then set -- "$@" coreutils; fi
if ! command -v ip >/dev/null 2>&1; then
    case "$manager" in apt-get|zypper) set -- "$@" iproute2 ;; *) set -- "$@" iproute ;; esac
fi
if ! command -v systemctl >/dev/null 2>&1 || [ ! -d /run/systemd/system ]; then
    echo "WARN: active systemd environment missing; use a supported host/VM, not a minimal container."
fi
if [ "$#" -eq 0 ]; then echo "No required CLI packages missing."; exit 0; fi
echo "Package manager: $manager"
printf 'Proposed packages: %s\n' "$*"
[ "$mode" = --apply ] || exit 0
[ "$(id -u)" -eq 0 ] || { echo "Run --apply as root." >&2; exit 1; }
# No repository bootstrap, no curl-to-shell, no force flags, no unattended
# acceptance: let the distro package manager display its transaction prompt.
case "$manager" in
    apt-get) apt-get install -- "$@" ;;
    dnf) dnf install -- "$@" ;;
    yum) yum install -- "$@" ;;
    zypper) zypper install -- "$@" ;;
esac
