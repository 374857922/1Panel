#!/bin/sh
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
kit=$(cd "$(dirname "$0")" && pwd -P)
mode=${1:---plan}
case "$mode" in --plan|--apply) ;; *) exit 2;; esac
[ "$#" -le 1 ] || exit 2
die() { echo "ERROR: $*" >&2; exit 1; }
profile=$(sh "$kit/host-profile.sh")
[ "$profile" = "$(cat "$kit/HOST-PROFILE")" ] || die "Vendor release/edition/architecture mismatch"
printf '%s\n' "$profile" | grep -qx family=rpm || die "Not an RPM host"
[ -d /run/systemd/system ] && command -v systemctl >/dev/null || die "Running systemd host required"
[ -x /usr/bin/python3 ] && /usr/bin/python3 -c 'import dnf' || die "Vendor DNF Python bindings required"
missing=""
check() {
  pkg=$1; shift
  for c in "$@"; do
    if ! command -v "$c" >/dev/null 2>&1; then
      echo "MISSING $c ($pkg)"
      case " $missing " in *" $pkg "*) ;; *) missing="$missing $pkg";; esac
    fi
  done
}
check coreutils sha256sum install od tr head chmod mkdir mktemp mv rm wc sleep id uname
check bash bash
check sed sed
check grep grep
check tar tar
check gzip gzip gunzip
check iproute ip ss
check util-linux unshare lsblk mount flock
check procps-ng ps free sysctl
check python3 python3
check curl curl
check openssl openssl
check zip zip
check unzip unzip
check findutils find xargs
check diffutils cmp
check gawk awk
rpm -q ca-certificates >/dev/null 2>&1 || missing="$missing ca-certificates"
command -v docker >/dev/null && docker compose version >/dev/null 2>&1 || die "Existing Docker and Compose required"
# Do not replace system Python. The supported release must satisfy Fleet's runtime.
# Kylin V10 SP3 2403 still ships a vendor-patched Python 3.7.
# Require the actual capabilities used by the maintenance tools.
if printf '%s\n' "$profile" | grep -Eq '^id=(kylin|uos|uniontech)
echo "Missing packages:${missing:- none}"
[ "$mode" = --apply ] || exit 0
[ "$(id -u)" = 0 ] || die "Root required"
sh "$kit/check-media.sh" "$kit"
[ -n "$missing" ] || exit 0
command -v unshare >/dev/null || die "unshare bootstrap required"
case "$kit" in *[!a-zA-Z0-9_./-]*) die "Unsafe media path";; esac
tmp=$(mktemp -d /var/tmp/fleet-rpm.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
# Only local repository; no network, external repos, plugins or key import.
# shellcheck disable=SC2086
env -i PATH="$PATH" HOME=/root LC_ALL=C unshare --net -- /usr/bin/python3 "$kit/rpm-transaction.py" "$kit/repo" "$tmp" $missing
out=$(sh "$0" --plan)
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q 'Missing packages: none$' || die "Dependencies remain missing"
; then min=7; else min=9; fi
/usr/bin/python3 -c 'import sys,sqlite3,ssl; assert sys.version_info >= (3,int(sys.argv[1])); assert hasattr(sqlite3.Connection,"backup")' "$min" || die "Vendor Python runtime lacks Fleet requirements; will not replace it"
echo "Missing packages:${missing:- none}"
[ "$mode" = --apply ] || exit 0
[ "$(id -u)" = 0 ] || die "Root required"
sh "$kit/check-media.sh" "$kit"
[ -n "$missing" ] || exit 0
command -v unshare >/dev/null || die "unshare bootstrap required"
case "$kit" in *[!a-zA-Z0-9_./-]*) die "Unsafe media path";; esac
tmp=$(mktemp -d /var/tmp/fleet-rpm.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
# Only local repository; no network, external repos, plugins or key import.
# shellcheck disable=SC2086
env -i PATH="$PATH" HOME=/root LC_ALL=C unshare --net -- /usr/bin/python3 "$kit/rpm-transaction.py" "$kit/repo" "$tmp" $missing
out=$(sh "$0" --plan)
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q 'Missing packages: none$' || die "Dependencies remain missing"
