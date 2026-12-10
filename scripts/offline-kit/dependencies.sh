#!/bin/sh
# Run only from an independently verified, root-controlled offline kit.
set -eu
umask 077
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; export PATH
CDPATH=; export CDPATH
kit=$(cd "$(dirname "$0")" && pwd -P)
mode=${1:---plan}
case "$mode" in --plan|--apply) ;; *) echo "usage: dependencies.sh [--plan|--apply]" >&2; exit 2;; esac
[ "$#" -le 2 ] || exit 2
case "${2:-}" in ""|--with-docker) ;; *) exit 2;; esac
die() { echo "ERROR: $*" >&2; exit 1; }
os_value() { sed -n "s/^$1=//p" /etc/os-release | sed 's/^"//;s/"$//'; }
id=$(os_value ID)
version=$(os_value VERSION_ID)
arch=$(uname -m)
case "$arch" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) die "Unsupported architecture";; esac
if [ -f "$kit/HOST-PROFILE" ]; then
    profile=$(sh "$kit/host-profile.sh")
    [ "$profile" = "$(cat "$kit/HOST-PROFILE")" ] || die "Vendor release/edition/architecture mismatch"
    printf '%s\n' "$profile" | grep -qx family=deb || die "Not a DEB vendor host"
    expected="$id-$version-$arch (vendor-specific)"
else
    case "$id:$version" in ubuntu:22.04|ubuntu:24.04|debian:12) ;; *) die "Unsupported distribution: $id $version";; esac
    expected="$id-$version-$arch"
    [ "$(cat "$kit/PROFILE")" = "$expected" ] || die "Wrong dependency kit: need $expected"
fi
[ -d /run/systemd/system ] && command -v systemctl >/dev/null || die "Running systemd host required"
command -v dpkg >/dev/null && command -v apt-get >/dev/null || die "APT/dpkg base system required"
[ "$(dpkg --print-architecture)" = "$arch" ] || die "Package architecture mismatch"
# Commands are grouped by the package that supplies them. Only missing
# functionality becomes an installation target; installed Docker is untouched.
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
check iproute2 ip ss
check util-linux unshare lsblk flock
check mount mount
check findutils find xargs
check diffutils cmp
# These are base-system bootstrap tools, not safely recoverable via this script.
command -v awk >/dev/null || die "awk is a bootstrap requirement"
check procps ps free sysctl
check python3 python3
check curl curl
check openssl openssl
check zip zip
check unzip unzip
if ! dpkg-query -W -f='${Status}' ca-certificates 2>/dev/null | grep -qx 'install ok installed'; then
    missing="$missing ca-certificates"
fi
if command -v python3 >/dev/null 2>&1; then
    if [ -f "$kit/HOST-PROFILE" ]; then min=7; else min=9; fi
    if ! python3 -c 'import sys,sqlite3,ssl; assert sys.version_info >= (3,int(sys.argv[1])); assert hasattr(sqlite3.Connection,"backup")' "$min" >/dev/null 2>&1; then
        die "Existing Python is incompatible; do not replace an administrator-managed interpreter"
    fi
fi
if [ "${2:-}" = --with-docker ] && ! command -v docker >/dev/null 2>&1; then
    check iptables iptables
fi
echo "Profile: $expected; missing packages:${missing:- none}"
[ "$mode" = --apply ] || exit 0
[ "$(id -u)" -eq 0 ] || die "Run --apply as root"
[ -n "$missing" ] || exit 0
# The verified media and all ancestors must be protected from untrusted writers.
sh "$kit/check-media.sh" "$kit"
# unshare and coreutils are bootstrap prerequisites, not safely installable
# if the very tools needed to establish the offline boundary are absent.
command -v unshare >/dev/null || die "util-linux/unshare required before offline transaction"
command -v sha256sum >/dev/null || die "sha256sum required for trusted bootstrap"
# Reject shell/path metacharacters in the file URI; never evaluate OS fields.
case "$kit" in *[!a-zA-Z0-9_./-]*) die "Kit path contains unsupported characters";; esac
tmp=$(mktemp -d /var/tmp/fleet-apt.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
mkdir -p "$tmp/lists/partial" "$tmp/cache/archives/partial"
printf 'deb [trusted=yes] file:%s/repo ./\n' "$kit" > "$tmp/sources.list"
cat > "$tmp/apt.conf" <<EOF
Dir::Etc::Parts "-";
Dir::Etc::Main "-";
Dir::Etc::sourcelist "$tmp/sources.list";
Dir::Etc::sourceparts "-";
Dir::State::Lists "$tmp/lists";
Dir::Cache "$tmp/cache";
APT::Sandbox::User "root";
APT::Install-Recommends "false";
APT::Install-Suggests "false";
Acquire::Retries "0";
Acquire::Languages "none";
EOF
apt_local() {
    # No inherited proxy, package hooks from apt.conf.d, or network namespace.
    env -i PATH="$PATH" HOME=/root LC_ALL=C DEBIAN_FRONTEND=noninteractive \
        APT_CONFIG="$tmp/apt.conf" unshare --net -- apt-get "$@"
}
apt_local update
# Reject removal and upgrades of existing packages. An incompatible patch
# baseline fails closed instead of silently changing unrelated host packages.
# The package set is from fixed identifiers above, never user input.
# shellcheck disable=SC2086
apt_local -s --no-remove install $missing > "$tmp/plan"
cat "$tmp/plan"
if grep -Eq '^Remv |^Inst [^ ]+ \[' "$tmp/plan"; then
    die "Transaction requires removal/upgrade; use a matching patched kit"
fi
# shellcheck disable=SC2086
apt_local -y --no-remove --no-upgrade install $missing
# Recheck all requirements rather than trusting package-manager exit alone.
out=$(sh "$0" --plan "${2:-}")
printf '%s\n' "$out"
printf '%s\n' "$out" | grep -q 'missing packages: none$' || die "Dependencies remain missing"
