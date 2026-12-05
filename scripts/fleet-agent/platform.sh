#!/bin/sh
# Source this file from the Fleet scripts; do not source /etc/os-release.
fleet_arch() {
    [ "$(uname -s)" = Linux ] || { echo "Fleet requires Linux." >&2; return 1; }
    case "$(uname -m)" in
        x86_64|amd64) printf '%s\n' amd64 ;;
        aarch64|arm64) printf '%s\n' arm64 ;;
        *) echo "Unsupported CPU architecture: $(uname -m)" >&2; return 1 ;;
    esac
}
fleet_require_systemd() {
    command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] ||
        { echo "A running systemd system instance is required; use a supported Linux host or VM." >&2; return 1; }
}
# Verify the ELF class, byte order and e_machine before running or replacing it.
# od is available in GNU coreutils on the supported distributions.
fleet_check_binary() {
    binary=$1
    expected=$(fleet_arch) || return 1
    [ -f "$binary" ] && [ ! -L "$binary" ] && [ -x "$binary" ] || { echo "Invalid executable: $binary" >&2; return 1; }
    magic=$(LC_ALL=C od -An -tx1 -N6 "$binary" | tr -d '[:space:]')
    machine=$(LC_ALL=C od -An -tx1 -j18 -N2 "$binary" | tr -d '[:space:]')
    [ "$magic" = 7f454c460201 ] || { echo "Expected 64-bit little-endian ELF." >&2; return 1; }
    case "$expected:$machine" in
        amd64:3e00|arm64:b700) ;;
        *) echo "Binary architecture mismatch: host=$expected ELF=$machine" >&2; return 1 ;;
    esac
}

# No package installation or host changes are performed by this check.
fleet_require_tools() {
    missing=""
    for tool in "$@"; do
        command -v "$tool" >/dev/null 2>&1 || missing="$missing $tool"
    done
    [ -z "$missing" ] && return 0
    printf 'Missing required tools:%s\n' "$missing" >&2
    if command -v apt-get >/dev/null 2>&1; then
        echo "Install missing utilities with APT (normally coreutils)." >&2
    elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
        echo "Install missing utilities with DNF/YUM (normally coreutils or coreutils-single)." >&2
    elif command -v zypper >/dev/null 2>&1; then
        echo "Install missing utilities with Zypper (normally coreutils)." >&2
    fi
    return 1
}
fleet_same_binary() {
    # cmp is absent in some minimal RPM images. SHA-256 uses coreutils.
    first=$(sha256sum < "$1") || return 1
    second=$(sha256sum < "$2") || return 1
    [ "$first" = "$second" ]
}
